package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"sort"
	"strings"
	"time"

	"clamshell/core/freeze"
	"clamshell/core/netx"
	"clamshell/core/notify"
	"clamshell/core/proc"
	"clamshell/core/prompt"
	"clamshell/core/state"
	"clamshell/tui"
)

type prodTUIBackend struct{}

func (prodTUIBackend) Status() tui.StatusSnapshot {
	st := buildStatus(statePath, configPath, batteryPct, netx.SignalPct)
	return tui.StatusSnapshot{
		Mode:    st.Mode,
		Battery: st.Battery,
		Frozen:  st.Frozen,
		Hotspot: st.Hotspot,
		Why:     st.Why,
	}
}

func (prodTUIBackend) InspectVitals(dryRun bool) tui.VitalsSnapshot {
	cfg := loadConfig()
	st, hasState := state.Read(statePath)
	deep := hasState == nil && st.Mode == "deep-coma"

	procs, _ := proc.List()
	self := os.Getpid()
	anc, childRoots := proc.ProtectedRoots(procs, self)
	kids := proc.ChildrenFrom(procs, childRoots)

	protCounts := map[string]int{}
	frzCounts := map[string]int{}
	thrCounts := map[string]int{}

	for _, p := range procs {
		dec, reason := freeze.Decide(freeze.Proc{
			PID:        p.PID,
			Name:       p.Name,
			ExePath:    p.ExePath,
			IsSelf:     p.PID == self,
			IsAncestor: anc[p.PID],
			IsChild:    kids[p.PID],
		}, deep)
		switch dec {
		case freeze.Freeze:
			frzCounts[p.Name]++
		case freeze.Throttle:
			thrCounts[p.Name]++
		default:
			if reason == "protected lineage" || reason == "agent runtime" || reason == "protected descendant" {
				protCounts[p.Name]++
			}
		}
	}

	ssid, pct, _ := netx.SignalPct()
	dbm := netx.PctToDbm(pct)
	visible, _ := netx.ScanVisible()
	found := netx.ContainsSSID(visible, cfg.HotspotName)

	discStatus := "not configured"
	if strings.TrimSpace(cfg.DiscordWebhook) != "" {
		discStatus = "armed (max 1/10m)"
	}

	uptime := ""
	planName := "Balanced"
	cpuCap := 100
	if hasState == nil && st.At != "" {
		if t0, err := time.Parse(time.RFC3339, st.At); err == nil {
			uptime = time.Since(t0).Round(time.Minute).String()
		}
		planName = "Coma"
		cpuCap = cfg.CPUComa
		if deep {
			cpuCap = cfg.CPUDeep
		}
	}

	insight := fmt.Sprintf("%d Bloat · hold-ping every %ds", sumCounts(frzCounts), cfg.HoldPingSec)
	if dryRun {
		insight = "Dry-run preview · 0 processes touched"
	}

	return tui.VitalsSnapshot{
		Insight:   insight,
		Protected: mapToGroups(protCounts, "alive"),
		Frozen:    mapToGroups(frzCounts, "bloat"),
		Throttled: mapToGroups(thrCounts, "EcoQoS"),
		Net: tui.NetSnapshot{
			SSID:          ssid,
			SignalPct:     pct,
			Dbm:           dbm,
			HoldInSec:     cfg.HoldPingSec,
			DiscordStatus: discStatus,
			HotspotFound:  found,
		},
		Power: tui.PowerSnapshot{
			PlanName: planName,
			CPUCap:   cpuCap,
			Uptime:   uptime,
		},
	}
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

func (prodTUIBackend) Enter(offline bool) error {
	args := []string{"enter", "--live"}
	if offline {
		args = append(args, "--offline")
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	var errBuf bytes.Buffer
	cmd := exec.Command(exe, args...)
	cmd.Stderr = &errBuf
	if err := cmd.Start(); err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()

	deadline := time.Now().Add(1500 * time.Millisecond)
	for time.Now().Before(deadline) {
		select {
		case err := <-done:
			if msg := strings.TrimSpace(errBuf.String()); msg != "" {
				return fmt.Errorf("%s", msg)
			}
			if err != nil {
				return err
			}
			return nil
		default:
		}
		if _, err := os.Stat(statePath); err == nil {
			return nil
		}
		time.Sleep(50 * time.Millisecond)
	}
	return nil
}

func (prodTUIBackend) Thaw() error {
	var errBuf bytes.Buffer
	code := thawCore(io.Discard, &errBuf)
	if msg := strings.TrimSpace(errBuf.String()); msg != "" {
		return fmt.Errorf("%s", msg)
	}
	if code != 0 {
		return fmt.Errorf("thaw exited with code %d", code)
	}
	return nil
}

func (prodTUIBackend) LoadSetupConfig() (tui.SetupConfig, bool) {
	if _, err := os.Stat(configPath); err != nil {
		return tui.SetupConfig{}, false
	}
	c := loadConfig()
	return tui.SetupConfig{
		HotspotName:    c.HotspotName,
		DiscordWebhook: c.DiscordWebhook,
	}, strings.TrimSpace(c.HotspotName) != ""
}

func (prodTUIBackend) SaveSetupConfig(sc tui.SetupConfig) error {
	c := loadConfig()
	c.HotspotName = sc.HotspotName
	c.DiscordWebhook = sc.DiscordWebhook
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(configPath, b, 0600)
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
	cmd := exec.Command("clip")
	cmd.Stdin = strings.NewReader(text)
	return cmd.Run()
}
