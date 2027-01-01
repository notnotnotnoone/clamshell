package main

import (
	"fmt"
	"os"
	"os/exec"
	"sort"
	"strings"
	"sync"
	"time"

	"clamshell/core/autostart"
	"clamshell/core/batt"
	"clamshell/core/freeze"
	"clamshell/core/netx"
	"clamshell/core/notify"
	"clamshell/core/power"
	"clamshell/core/proc"
	"clamshell/core/prompt"
	"clamshell/core/session"
	"clamshell/tui"
)

type prodTUIBackend struct{}

// tidied is closed once tidyUp has repaired what was left behind and started the helper.
var tidied = make(chan struct{})

// awaitTidy keeps the first status from showing Auto as off while the helper is still starting.
var awaitTidy = sync.OnceFunc(waitTidied)

func waitTidied() {
	select {
	case <-tidied:
	case <-time.After(3 * time.Second):
	}
}

// autoWorks is false when the helper is dead, so that turning Auto on again repairs it.
func autoWorks() bool { return autoEnabled() && autostart.HostRunning() }

func (prodTUIBackend) Status() tui.StatusSnapshot {
	awaitTidy()
	st := readStatus()
	s := tui.StatusSnapshot{
		Mode:            st.Mode,
		Battery:         st.Battery,
		BatteryCritical: loadConfig().BatteryCritical,
		Frozen:          st.Frozen,
		Slowed:          st.Slowed,
		CPUCap:          st.CPUCap,
		Hotspot:         st.Hotspot,
		Why:             st.Why,
		Auto:            autoWorks(),
	}
	if b, err := batt.Read(); err == nil {
		s.Charging = b.Charging
		s.BatteryLife = batt.FormatRemaining(b.RemainingSec, b.Charging, b.NoBattery)
	}
	if procs, err := proc.List(); err == nil {
		s.AgentRunning = proc.HasAgent(procs)
	}
	return s
}

func (prodTUIBackend) AutoEnabled() bool     { return autoWorks() }
func (prodTUIBackend) SetAuto(on bool) error { return setAuto(on) }

func (prodTUIBackend) InspectVitals(dryRun bool) tui.VitalsSnapshot {
	cfg := loadConfig()
	st, active := newEngine(statePath()).Current()
	deep := active && st.Mode == session.ModeDeep

	protCounts := map[string]int{}
	frzCounts := map[string]int{}
	thrCounts := map[string]int{}
	_, verdicts, _ := classifyNow(cfg.rules())
	for _, v := range verdicts {
		switch {
		case v.Decision == freeze.Freeze:
			frzCounts[v.Name]++
		case v.Decision == freeze.Throttle:
			thrCounts[v.Name]++
		case v.Protected():
			protCounts[v.Name]++
		}
	}
	if active && !dryRun {
		// Show what is really frozen, not what would be now.
		frzCounts, thrCounts = map[string]int{}, map[string]int{}
		for _, p := range st.Frozen {
			frzCounts[p.Name]++
		}
		for _, p := range st.Throttled {
			thrCounts[p.Name]++
		}
	}

	ssid, pct, _ := netx.SignalPct()
	dbm := netx.PctToDbm(pct)
	visDetailed, _ := netx.ScanVisibleDetailed()
	visibleNames := make([]string, 0, len(visDetailed))
	networks := make([]tui.VisibleNetworkInfo, 0, len(visDetailed))
	for _, vn := range visDetailed {
		visibleNames = append(visibleNames, vn.SSID)
		networks = append(networks, tui.VisibleNetworkInfo{
			SSID:      vn.SSID,
			SignalPct: vn.SignalPct,
			Dbm:       vn.Dbm,
			Band:      vn.Band,
			IsTarget:  netx.SameSSID(vn.SSID, cfg.HotspotName),
			IsCurrent: netx.SameSSID(vn.SSID, ssid),
		})
	}
	found := netx.ContainsSSID(visibleNames, cfg.HotspotName)
	if !found && cfg.HotspotName != "" {
		// The cached list may not include a hotspot that just came into range.
		if ok, err := netx.Visible(cfg.HotspotName); err == nil {
			found = ok
		}
	}
	pingMS, connected := netx.PingMS(500 * time.Millisecond)

	discStatus := "not configured"
	if strings.TrimSpace(cfg.DiscordWebhook) != "" {
		discStatus = "armed (max 1/10m)"
	}

	uptime := ""
	cpuCap := 100
	if active {
		if t0, err := time.Parse(time.RFC3339, st.At); err == nil {
			uptime = time.Since(t0).Round(time.Minute).String()
		}
		cpuCap = cfg.CPUComa
		if deep {
			cpuCap = cfg.CPUDeep
		}
	}

	plans, _ := power.List()

	cpuLoad := -1
	if load, err := power.CPULoadPct(); err == nil {
		cpuLoad = load
	}
	memStats, memErr := power.ReadMemory()
	ramUsedPct := -1
	if memErr == nil {
		ramUsedPct = memStats.UsedPct
	}
	bat, batErr := batt.Read()
	remText := "—"
	healthPct := -1
	var rateW, remWh, fullWh, designWh float64
	var charging bool
	if batErr == nil {
		remText = batt.FormatRemaining(bat.RemainingSec, bat.Charging, bat.NoBattery)
		healthPct = bat.HealthPct
		rateW = bat.RateWatts
		remWh = bat.RemainingWh
		fullWh = bat.FullChargeWh
		designWh = bat.DesignWh
		charging = bat.Charging
	}

	insight := fmt.Sprintf("%d Bloat · hold-ping every %ds", sumCounts(frzCounts), cfg.HoldPingSec)
	if !active {
		insight = fmt.Sprintf("%d Bloat would freeze", sumCounts(frzCounts))
	}
	if dryRun {
		insight = "Dry-run preview · 0 processes touched"
	}

	return tui.VitalsSnapshot{
		Insight:   insight,
		InComa:    active && !dryRun,
		Protected: mapToGroups(protCounts, "alive"),
		Frozen:    mapToGroups(frzCounts, "bloat"),
		Throttled: mapToGroups(thrCounts, "slowed"),
		Net: tui.NetSnapshot{
			SSID:          ssid,
			SignalPct:     pct,
			Dbm:           dbm,
			PingMS:        pingMS,
			HoldInSec:     cfg.HoldPingSec,
			DiscordStatus: discStatus,
			HotspotFound:  found,
			Connected:     connected,
			TargetHotspot: cfg.HotspotName,
			Networks:      networks,
		},
		Power: tui.PowerSnapshot{
			PlanName:      activePlanName(plans),
			CPUCap:        cpuCap,
			CPULoadPct:    cpuLoad,
			Uptime:        uptime,
			RateWatts:     rateW,
			Charging:      charging,
			RemainingWh:   remWh,
			FullChargeWh:  fullWh,
			DesignWh:      designWh,
			HealthPct:     healthPct,
			RemainingText: remText,
			RAMUsedGB:     memStats.UsedGB,
			RAMTotalGB:    memStats.TotalGB,
			RAMUsedPct:    ramUsedPct,
		},
	}
}

func activePlanName(plans []power.Plan) string {
	for _, p := range plans {
		if p.Active {
			return p.Name
		}
	}
	return ""
}

func sumCounts(m map[string]int) int {
	n := 0
	for _, v := range m {
		n += v
	}
	return n
}

func mapToGroups(m map[string]int, role string) []tui.ProcessGroup {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]tui.ProcessGroup, 0, len(keys))
	for _, k := range keys {
		out = append(out, tui.ProcessGroup{Name: k, Count: m[k], Role: role})
	}
	return out
}

func (prodTUIBackend) Enter(offline bool) error { return requestEnter(offline) }

func (prodTUIBackend) Thaw() error {
	_, err := requestThaw()
	return err
}

func (prodTUIBackend) LoadSetupConfig() (tui.SetupConfig, bool) {
	c := loadConfig()
	_, err := os.Stat(configPath())
	return tui.SetupConfig{HotspotName: c.HotspotName, DiscordWebhook: c.DiscordWebhook}, err == nil
}

func (prodTUIBackend) SaveSetupConfig(sc tui.SetupConfig) error {
	c := loadConfig()
	c.HotspotName = sc.HotspotName
	c.DiscordWebhook = sc.DiscordWebhook
	return saveConfig(configPath(), c)
}

func (prodTUIBackend) ListWifiProfiles() []string {
	return netx.ListAllWiFi()
}

func scrubWebhookErr(err error, webhook string) error {
	if err == nil {
		return nil
	}
	msg := err.Error()
	if trimmed := strings.TrimSpace(webhook); trimmed != "" {
		masked := tui.MaskWebhook(trimmed)
		msg = strings.ReplaceAll(msg, webhook, masked)
		msg = strings.ReplaceAll(msg, trimmed, masked)
		if idx := strings.Index(trimmed, "/webhooks/"); idx >= 0 {
			if secret := trimmed[idx+len("/webhooks/"):]; secret != "" {
				msg = strings.ReplaceAll(msg, secret, "••••")
			}
		}
	}
	return fmt.Errorf("%s", msg)
}

func (prodTUIBackend) TestDiscordBuzz(webhook string) error {
	if strings.TrimSpace(webhook) == "" {
		return fmt.Errorf("webhook URL is empty")
	}
	lim := notify.New(10 * time.Minute)
	return scrubWebhookErr(lim.Send(webhook, "CLAMSHELL TEST BUZZ — Discord alerts armed."), webhook)
}

func (prodTUIBackend) ListPrompts() []tui.PromptItem {
	home, _ := os.UserHomeDir()
	repo, _ := os.Getwd()
	raw := buildPromptList(agentPaths(home, repo))
	out := make([]tui.PromptItem, 0, len(raw))
	for _, r := range raw {
		out = append(out, tui.PromptItem{
			Agent:     r.Agent,
			Path:      r.Path,
			Installed: r.Installed,
			Outdated:  r.Outdated,
		})
	}
	return out
}

func (prodTUIBackend) InstallPrompt(agent string) (tui.PromptItem, error) {
	home, _ := os.UserHomeDir()
	repo, _ := os.Getwd()
	paths := agentPaths(home, repo)
	p, ok := paths[agent]
	if !ok {
		return tui.PromptItem{Agent: agent, Err: "unknown agent"}, fmt.Errorf("unknown agent %q", agent)
	}
	if err := prompt.Install(p); err != nil {
		fix := fmt.Sprintf("Append this managed block to %s:\n%s\n%s\n%s", p, prompt.Start, prompt.Snippet, prompt.End)
		return tui.PromptItem{Agent: agent, Path: p, Installed: false, Err: err.Error(), FixPrompt: fix}, err
	}
	return tui.PromptItem{Agent: agent, Path: p, Installed: true}, nil
}

func (p prodTUIBackend) InstallAllPrompts() ([]tui.PromptItem, error) {
	home, _ := os.UserHomeDir()
	repo, _ := os.Getwd()
	paths := agentPaths(home, repo)
	var firstErr error
	items := make([]tui.PromptItem, 0, len(paths))
	for _, k := range sortedAgentKeys(paths) {
		if !agentInUse(k, paths[k]) {
			continue
		}
		it, err := p.InstallPrompt(k)
		if err != nil && firstErr == nil {
			firstErr = err
		}
		items = append(items, it)
	}
	return items, firstErr
}

func (prodTUIBackend) UninstallPrompt(agent string) (tui.PromptItem, error) {
	home, _ := os.UserHomeDir()
	repo, _ := os.Getwd()
	paths := agentPaths(home, repo)
	p, ok := paths[agent]
	if !ok {
		return tui.PromptItem{Agent: agent, Err: "unknown agent"}, fmt.Errorf("unknown agent %q", agent)
	}
	if err := prompt.Uninstall(p); err != nil {
		return tui.PromptItem{Agent: agent, Path: p, Err: err.Error()}, err
	}
	return tui.PromptItem{Agent: agent, Path: p, Installed: false}, nil
}

func (prodTUIBackend) CopyToClipboard(text string) error {
	cmd := hidden(exec.Command("clip"))
	cmd.Stdin = strings.NewReader(text)
	return cmd.Run()
}
