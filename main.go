package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"golang.org/x/sys/windows"

	"clamshell/core/batt"
	"clamshell/core/freeze"
	"clamshell/core/hotspot"
	"clamshell/core/lid"
	"clamshell/core/netx"
	"clamshell/core/notify"
	"clamshell/core/power"
	"clamshell/core/proc"
	"clamshell/core/prompt"
	"clamshell/core/reaper"
	"clamshell/core/state"
	"clamshell/tui"
)

const (
	esContinuous     uint32 = 0x80000000
	esSystemRequired uint32 = 0x00000001
)

// Anchored to the executable so `coma thaw` works from any folder.
var (
	statePath  = besideExe(".coma-state.json")
	configPath = besideExe("config.json")
)

func besideExe(name string) string {
	exe, err := os.Executable()
	if err != nil {
		return name
	}
	return filepath.Join(filepath.Dir(exe), name)
}

func setExecState(flags uint32) {
	dll := windows.NewLazySystemDLL("kernel32.dll")
	fn := dll.NewProc("SetThreadExecutionState")
	_, _, _ = fn.Call(uintptr(flags))
}

type Status struct {
	Mode    string `json:"mode"`
	Battery int    `json:"battery"`
	Frozen  int    `json:"frozen"`
	Hotspot string `json:"hotspot"`
	Why     string `json:"why"`
}

type Config struct {
	HotspotName     string `json:"hotspotName"`
	DiscordWebhook  string `json:"discordWebhook"`
	WeakDbm         int    `json:"weakDbm"`
	LoopSec         int    `json:"loopSec"`
	HoldPingSec     int    `json:"holdPingSec"`
	ZombieNormalSec int    `json:"zombieNormalSec"`
	ZombieDeepSec   int    `json:"zombieDeepSec"`
	BatteryDeep     int    `json:"batteryDeep"`
	BatteryCritical int    `json:"batteryCritical"`
	CPUComa         int    `json:"cpuComa"`
	CPUDeep         int    `json:"cpuDeep"`
}

func applyConfigDefaults(c *Config) {
	if c.WeakDbm == 0 {
		c.WeakDbm = -70
	}
	if c.LoopSec == 0 {
		c.LoopSec = 30
	}
	if c.HoldPingSec == 0 {
		c.HoldPingSec = 80
	}
	if c.ZombieNormalSec == 0 {
		c.ZombieNormalSec = 180
	}
	if c.ZombieDeepSec == 0 {
		c.ZombieDeepSec = 60
	}
	if c.BatteryDeep == 0 {
		c.BatteryDeep = 20
	}
	if c.BatteryCritical == 0 {
		c.BatteryCritical = 10
	}
	if c.CPUComa == 0 {
		c.CPUComa = 25
	}
	if c.CPUDeep == 0 {
		c.CPUDeep = 15
	}
}

func loadConfigFrom(path string) Config {
	var c Config
	b, err := os.ReadFile(path)
	if err != nil {
		if !os.IsNotExist(err) {
			fmt.Fprintf(os.Stderr, "warning: failed to read %s: %v\n", path, err)
		}
		applyConfigDefaults(&c)
		return c
	}
	if err := json.Unmarshal(b, &c); err != nil {
		fmt.Fprintf(os.Stderr, "warning: failed to parse %s: %v\n", path, err)
	}
	applyConfigDefaults(&c)
	return c
}

func loadConfig() Config {
	return loadConfigFrom(configPath)
}

func batteryPct() int {
	st, err := batt.Read()
	if err != nil {
		return -1
	}
	return st.Percent
}

func buildStatus(stPath, cfgPath string, batFn func() int, netFn func() (string, int, error)) Status {
	st := Status{
		Mode:    "normal",
		Battery: batFn(),
		Frozen:  0,
		Hotspot: "unknown",
		Why:     "daemon not running (enter --live to start)",
	}
	if s, err := state.Read(stPath); err == nil {
		st.Mode = s.Mode
		if st.Mode == "" {
			st.Mode = "coma"
		}
		st.Frozen = len(s.Frozen)
		if st.Mode == "deep-coma" {
			st.Why = "deep-coma: light browser only, close in 60s or reaped"
		} else {
			st.Why = fmt.Sprintf("coma active (pid=%d, throttled=%d)", s.DaemonPID, len(s.Throttled))
		}
	}
	if _, err := os.Stat(cfgPath); err == nil {
		c := loadConfigFrom(cfgPath)
		ssid, pct, _ := netFn()
		st.Hotspot = fmt.Sprintf("ssid=%s pct=%d weakDbm=%d want=%s", ssid, pct, netx.PctToDbm(pct), c.HotspotName)
	}
	return st
}

func cmdStatus(jsonOut bool) int {
	st := buildStatus(statePath, configPath, batteryPct, netx.SignalPct)
	if jsonOut {
		b, _ := json.MarshalIndent(st, "", "  ")
		fmt.Println(string(b))
		return 0
	}
	fmt.Printf("mode=%s battery=%d frozen=%d\n hotspot: %s\n %s\n", st.Mode, st.Battery, st.Frozen, st.Hotspot, st.Why)
	return 0
}

type dryRunRow struct {
	pid  int
	name string
	dec  freeze.Decision
	why  string
}

func buildDryRunRows(procs []proc.Info, selfPID int) []dryRunRow {
	anc, childRoots := proc.ProtectedRoots(procs, selfPID)
	kids := proc.ChildrenFrom(procs, childRoots)
	rows := make([]dryRunRow, 0, len(procs))
	for _, p := range procs {
		fp := freeze.Proc{
			PID:        p.PID,
			Name:       p.Name,
			ExePath:    p.ExePath,
			IsSelf:     p.PID == selfPID,
			IsAncestor: anc[p.PID],
			IsChild:    kids[p.PID],
		}
		d, why := freeze.Decide(fp, false)
		rows = append(rows, dryRunRow{pid: p.PID, name: p.Name, dec: d, why: why})
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].pid < rows[j].pid })
	return rows
}

func enumerate() {
	procs, err := proc.List()
	if err != nil {
		fmt.Fprintln(os.Stderr, "list error:", err)
		os.Exit(1)
	}
	selfPID := int(windows.GetCurrentProcessId())
	for _, r := range buildDryRunRows(procs, selfPID) {
		fmt.Printf("%6d %-28s %-8s %s\n", r.pid, r.name, r.dec, r.why)
	}
}

func doThaw() int {
	return thawCore(os.Stdout, os.Stderr)
}

func thawCore(out, errOut io.Writer) int {
	return thawStateTo(statePath, int(windows.GetCurrentProcessId()), out, errOut)
}

func thawStateTo(stPath string, selfPID int, out, errOut io.Writer) int {
	s, err := state.Read(stPath)
	if err != nil {
		fmt.Fprintln(out, "no state (nothing frozen?)")
		return 0
	}
	// Resume in reverse order so child/dependent processes thaw cleanly.
	for i := len(s.Frozen) - 1; i >= 0; i-- {
		_ = freeze.Resume(s.Frozen[i])
	}
	for _, pid := range s.Throttled {
		_ = freeze.RestoreThrottled(pid)
	}
	if s.OriginalPlan != "" && s.OriginalPlan != "demo" {
		if err := power.Activate(s.OriginalPlan); err != nil {
			fmt.Fprintln(errOut, "restore plan failed:", err)
		}
		if s.ComaPlan != "" {
			_ = power.Delete(s.ComaPlan)
		}
	}
	setExecState(esContinuous)
	_ = os.Remove(stPath)
	if s.DaemonPID > 0 && s.DaemonPID != selfPID {
		if daemonProc, err := os.FindProcess(s.DaemonPID); err == nil {
			_ = daemonProc.Kill()
			_ = daemonProc.Release()
		}
	}
	fmt.Fprintln(out, "thawed, plan restored")
	return 0
}

func checkEnterPreconditions(c Config, offline bool, stPath string) error {
	if !offline && strings.TrimSpace(c.HotspotName) == "" {
		return fmt.Errorf("hotspotName is empty in %s (set hotspotName or pass --offline)", configPath)
	}
	if existing, err := state.Read(stPath); err == nil && existing.ComaPlan != "" {
		return fmt.Errorf("already in coma mode; run coma thaw first")
	}
	return nil
}

func doEnter(live, offline, simulateLidOpen bool) int {
	c := loadConfig()
	if !live {
		fmt.Println("SAFE MODE (no mutation). Run `coma enter --live` to actually freeze. Showing dry-run:")
		enumerate()
		return 0
	}
	if err := checkEnterPreconditions(c, offline, statePath); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}

	plans, err := power.List()
	if err != nil {
		fmt.Fprintln(os.Stderr, "power list failed:", err)
		return 1
	}
	orig := power.Active(plans)
	if orig == "" {
		fmt.Fprintln(os.Stderr, "power list failed: no active power plan found")
		return 1
	}
	comaGUID, err := power.Clone(orig, "Coma")
	if err != nil {
		fmt.Fprintln(os.Stderr, "clone failed:", err)
		return 1
	}

	selfPID := int(windows.GetCurrentProcessId())
	st := state.File{
		OriginalPlan: orig,
		ComaPlan:     comaGUID,
		DaemonPID:    selfPID,
		Mode:         "coma",
		At:           time.Now().Format(time.RFC3339),
	}
	// Persist state BEFORE activating/tuning/freezing so crash/thaw can always recover.
	if err := state.Write(statePath, st); err != nil {
		fmt.Fprintln(os.Stderr, "state write failed:", err)
		_ = power.Delete(comaGUID)
		return 1
	}

	if err := power.Activate(comaGUID); err != nil {
		fmt.Fprintln(os.Stderr, "activate failed:", err)
		_ = power.Delete(comaGUID)
		_ = os.Remove(statePath)
		return 1
	}
	if err := power.Tune(c.CPUComa); err != nil {
		fmt.Fprintln(os.Stderr, "tune failed:", err)
	}
	// Keep system awake while screen may still sleep.
	setExecState(esContinuous | esSystemRequired)

	procs, err := proc.List()
	if err != nil {
		fmt.Fprintln(os.Stderr, "list failed:", err)
		doThaw()
		return 1
	}
	shadow, shadowErr := freeze.NewShadowRealm()
	if shadowErr != nil {
		fmt.Fprintf(os.Stderr, "warning: shadow realm job object unavailable: %v\n", shadowErr)
	}
	defer shadow.Release()

	anc, childRoots := proc.ProtectedRoots(procs, selfPID)
	kids := proc.ChildrenFrom(procs, childRoots)
	var frozen, throttled []int
	for _, p := range procs {
		fp := freeze.Proc{
			PID:        p.PID,
			Name:       p.Name,
			ExePath:    p.ExePath,
			IsSelf:     p.PID == selfPID,
			IsAncestor: anc[p.PID],
			IsChild:    kids[p.PID],
		}
		d, _ := freeze.Decide(fp, false)
		switch d {
		case freeze.Freeze:
			if err := freeze.Suspend(p.PID); err == nil {
				frozen = append(frozen, p.PID)
			}
		case freeze.Throttle:
			if err := shadow.Banish(p.PID); err == nil {
				throttled = append(throttled, p.PID)
			}
		}
	}
	st.Frozen = frozen
	st.Throttled = throttled
	if err := state.Write(statePath, st); err != nil {
		fmt.Fprintln(os.Stderr, "state update failed:", err)
	}

	fmt.Printf("coma on: frozen=%d throttled=%d cpu=%d hold=%s (daemon running, Ctrl+C to thaw)\n", len(frozen), len(throttled), c.CPUComa, c.HotspotName)
	runDaemon(c, offline, simulateLidOpen, shadow)
	return 0
}

func runDaemon(c Config, offline, simulateLidOpen bool, shadow *freeze.ShadowRealm) {
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt)
	defer signal.Stop(sig)

	mode := "coma"
	pingFails := 0
	zReaper := reaper.New()
	limiter := notify.New(10 * time.Minute)

	batTick := time.NewTicker(60 * time.Second)
	hotTick := time.NewTicker(time.Duration(c.LoopSec) * time.Second)
	holdTick := time.NewTicker(time.Duration(c.HoldPingSec) * time.Second)
	reapTick := time.NewTicker(30 * time.Second)
	defer batTick.Stop()
	defer hotTick.Stop()
	defer holdTick.Stop()
	defer reapTick.Stop()

	var watcher *lid.Watcher
	var lidEvents <-chan lid.Event
	if simulateLidOpen {
		w, simCh := lid.NewSimulated()
		watcher = w
		lidEvents = w.Events()
		go func() {
			time.Sleep(100 * time.Millisecond)
			simCh <- lid.Event{Open: true}
		}()
	} else {
		w, err := lid.Start()
		if err != nil {
			fmt.Fprintf(os.Stderr, "warning: lid watcher unavailable: %v\n", err)
		} else {
			watcher = w
			lidEvents = w.Events()
		}
	}
	if watcher != nil {
		defer watcher.Stop()
	}

	for {
		select {
		case <-sig:
			fmt.Println("\nCtrl+C: thawing")
			doThaw()
			return
		case ev, ok := <-lidEvents:
			if !ok {
				lidEvents = nil
				continue
			}
			if ev.Open {
				fmt.Println("\nlid opened: thawing")
				doThaw()
				return
			}
		case <-batTick.C:
			if _, err := os.Stat(statePath); os.IsNotExist(err) {
				setExecState(esContinuous)
				return
			}
			pct := batteryPct()
			if pct >= 0 && pct <= c.BatteryCritical {
				fmt.Printf("critical %d%%: thaw+hibernate\n", pct)
				doThaw()
				if err := powerDown(criticalSteps(), criticalReporter(c.DiscordWebhook)); err != nil {
					fmt.Fprintln(os.Stderr, "could not power down, battery is draining:", err)
				}
				return
			}
			if pct >= 0 && pct <= c.BatteryDeep && mode != "deep-coma" {
				mode = "deep-coma"
				_ = power.SetCPUMax(c.CPUDeep)
				if s, err := state.Read(statePath); err == nil {
					s.Mode = "deep-coma"
					if procs, err := proc.List(); err == nil {
						selfPID := int(windows.GetCurrentProcessId())
						anc, childRoots := proc.ProtectedRoots(procs, selfPID)
						kids := proc.ChildrenFrom(procs, childRoots)
						seen := make(map[int]bool, len(s.Throttled))
						for _, pid := range s.Throttled {
							seen[pid] = true
						}
						for _, p := range procs {
							fp := freeze.Proc{
								PID:        p.PID,
								Name:       p.Name,
								ExePath:    p.ExePath,
								IsSelf:     p.PID == selfPID,
								IsAncestor: anc[p.PID],
								IsChild:    kids[p.PID],
							}
							if d, _ := freeze.Decide(fp, true); d == freeze.Throttle && !seen[p.PID] {
								if err := shadow.Banish(p.PID); err == nil {
									s.Throttled = append(s.Throttled, p.PID)
									seen[p.PID] = true
								}
							}
						}
					}
					_ = state.Write(statePath, s)
				}
			}
		case <-hotTick.C:
			if offline {
				continue
			}
			ssid, pct, _ := netx.SignalPct()
			alive := netx.Alive(4 * time.Second)
			if !alive {
				pingFails++
			} else {
				pingFails = 0
			}
			onHotspot := c.HotspotName != "" && strings.EqualFold(strings.TrimSpace(ssid), strings.TrimSpace(c.HotspotName))
			dbm := netx.PctToDbm(pct)
			visible := false
			if !onHotspot && c.HotspotName != "" && (dbm < c.WeakDbm || (!alive && pingFails >= 2)) {
				ssids, _ := netx.ScanVisible()
				visible = netx.ContainsSSID(ssids, c.HotspotName)
			}
			in := hotspot.Input{
				PingOK:         alive,
				SignalDbm:      dbm,
				OnHotspot:      onHotspot,
				HotspotVisible: visible,
				HasNet:         alive || pct > 0,
			}
			switch hotspot.Decide(in, c.WeakDbm, pingFails) {
			case hotspot.Connect:
				if c.HotspotName != "" {
					_ = netx.Connect(c.HotspotName)
				}
			case hotspot.Notify:
				if c.DiscordWebhook != "" {
					_, _ = limiter.SendIfAllowed(time.Now(), c.DiscordWebhook, "TURN ON HOTSPOT — WiFi dying, need HS in ~60s")
				}
			}
		case <-holdTick.C:
			if offline {
				continue
			}
			_ = netx.HoldPing(4 * time.Second)
		case <-reapTick.C:
			procs, err := proc.List()
			if err != nil {
				continue
			}
			selfPID := int(windows.GetCurrentProcessId())
			anc, childRoots := proc.ProtectedRoots(procs, selfPID)
			kids := proc.ChildrenFrom(procs, childRoots)
			cands := make([]reaper.Candidate, 0, len(procs))
			for _, p := range procs {
				cands = append(cands, reaper.Candidate{
					PID:        p.PID,
					Name:       p.Name,
					IsSelf:     p.PID == selfPID,
					IsAncestor: anc[p.PID],
					IsChild:    kids[p.PID],
				})
			}
			threshSec := c.ZombieNormalSec
			if mode == "deep-coma" {
				threshSec = c.ZombieDeepSec
			}
			for _, cand := range zReaper.Tick(time.Now(), cands, time.Duration(threshSec)*time.Second) {
				if mode == "deep-coma" {
					_ = shadow.Banish(cand.PID)
				}
				_ = reaper.KillTree(cand.PID)
			}
		}
	}
}

// criticalReporter logs to stderr and, since the lid is likely shut, to Discord.
func criticalReporter(webhook string) func(string) {
	return func(msg string) {
		fmt.Fprintln(os.Stderr, msg)
		if webhook == "" {
			return
		}
		// No cooldown: an earlier hotspot notice must not swallow this one.
		if err := notify.New(0).Send(webhook, msg); err != nil {
			fmt.Fprintln(os.Stderr, "discord notify failed:", scrubWebhookErr(err, webhook))
		}
	}
}

func agentPaths(home, repo string) map[string]string {
	return map[string]string{
		"claude":      filepath.Join(home, ".claude", "CLAUDE.md"),
		"codex":       filepath.Join(home, ".codex", "AGENTS.md"),
		"opencode":    filepath.Join(home, ".config", "opencode", "AGENTS.md"),
		"project":     filepath.Join(repo, "AGENTS.md"),
		"antigravity": filepath.Join(home, ".gemini", "AGENTS.md"),
		"openclaw":    filepath.Join(home, ".openclaw", "workspace", "AGENTS.md"),
		"grok":        filepath.Join(home, ".grok", "AGENTS.md"),
		"copilot":     filepath.Join(home, ".copilot", "copilot-instructions.md"),
		"cline":       filepath.Join(home, "Documents", "Cline", "Rules", "coma.md"),
		"agents":      filepath.Join(home, ".agents", "AGENTS.md"),
		"roo":         filepath.Join(home, ".roo", "rules", "coma.md"),
		"continue":    filepath.Join(repo, ".continue", "rules", "coma.md"),
	}
}

type promptListItem struct {
	Agent     string `json:"agent"`
	Path      string `json:"path"`
	Installed bool   `json:"installed"`
}

func sortedAgentKeys(paths map[string]string) []string {
	keys := make([]string, 0, len(paths))
	for k := range paths {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func buildPromptList(paths map[string]string) []promptListItem {
	keys := sortedAgentKeys(paths)
	items := make([]promptListItem, 0, len(keys))
	for _, k := range keys {
		p := paths[k]
		items = append(items, promptListItem{
			Agent:     k,
			Path:      p,
			Installed: prompt.IsInstalled(p),
		})
	}
	return items
}

func cmdInstallPrompt(args []string) int {
	home, _ := os.UserHomeDir()
	repo, _ := os.Getwd()
	return runInstallPrompt(args, agentPaths(home, repo))
}

func runInstallPrompt(args []string, paths map[string]string) int {
	keys := sortedAgentKeys(paths)
	if len(args) == 0 || args[0] == "--list" {
		b, err := json.MarshalIndent(buildPromptList(paths), "", "  ")
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		fmt.Println(string(b))
		return 0
	}
	if args[0] == "--agent" && len(args) > 1 {
		name := args[1]
		if name == "all-file-based" {
			ok, fail := 0, 0
			for _, k := range keys {
				if err := prompt.Install(paths[k]); err != nil {
					fmt.Fprintf(os.Stderr, "FAIL %s: %v (copy snippet manually)\n", k, err)
					fail++
				} else {
					ok++
				}
			}
			fmt.Printf("done ok=%d fail=%d\n", ok, fail)
			if fail > 0 {
				return 1
			}
			return 0
		}
		p, ok := paths[name]
		if !ok {
			fmt.Fprintf(os.Stderr, "unknown agent %q\n", name)
			return 1
		}
		if err := prompt.Install(p); err != nil {
			fmt.Fprintf(os.Stderr, "FAIL: %v\nfixPrompt: append snippet to %s with %q block\n", err, p, prompt.Start)
			return 1
		}
		fmt.Printf("installed %s\n", p)
		return 0
	}
	if args[0] == "--uninstall" {
		for _, k := range keys {
			_ = prompt.Uninstall(paths[k])
		}
		fmt.Println("uninstalled (best effort)")
		return 0
	}
	fmt.Fprintln(os.Stderr, "usage: install-prompt --list | --agent <name|all-file-based> | --uninstall")
	return 1
}

func parseDemoFlag(args []string) string {
	for i := 0; i < len(args); i++ {
		if args[i] == "--demo" && i+1 < len(args) {
			return args[i+1]
		}
		if strings.HasPrefix(args[i], "--demo=") {
			return strings.TrimPrefix(args[i], "--demo=")
		}
	}
	return ""
}

func cmdTUI(args []string) int {
	demo := parseDemoFlag(args)
	var b tui.Backend = prodTUIBackend{}
	if demo != "" {
		b = tui.NewDemoBackend(demo)
	}
	if err := tui.Run(b, tui.Options{DemoMode: demo}); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return 0
}

func main() {
	if len(os.Args) < 2 {
		fmt.Println("coma: enter|exit|status|check|thaw|dry-run|install-prompt|tui")
		os.Exit(1)
	}
	switch os.Args[1] {
	case "status":
		jsonOut := len(os.Args) > 2 && os.Args[2] == "--json"
		os.Exit(cmdStatus(jsonOut))
	case "check":
		os.Exit(cmdStatus(true))
	case "dry-run":
		enumerate()
		return
	case "enter":
		live, offline, simulateLid := false, false, false
		for _, a := range os.Args[2:] {
			switch a {
			case "--live":
				live = true
			case "--offline":
				offline = true
			case "--simulate-lid", "--simulate-lid-open":
				simulateLid = true
			}
		}
		os.Exit(doEnter(live, offline, simulateLid))
	case "exit", "thaw":
		os.Exit(doThaw())
	case "install-prompt":
		os.Exit(cmdInstallPrompt(os.Args[2:]))
	case "tui":
		os.Exit(cmdTUI(os.Args[2:]))
	default:
		fmt.Fprintln(os.Stderr, "unknown command")
		os.Exit(1)
	}
}
