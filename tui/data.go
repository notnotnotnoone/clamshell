package tui

import (
	"fmt"
	"strings"
	"sync"
)

type StatusSnapshot struct {
	Mode        string
	Battery     int
	Charging    bool // plugged in
	BatteryLife string
	// BatteryCritical is the percentage at which Coma no longer starts.
	BatteryCritical int
	Frozen          int
	Slowed          int
	CPUCap          int    // percent; 100 when the CPU is not capped
	Hotspot         string // ok | weak | missing | off | unknown
	Why             string
	// Auto: closing the lid on battery enters Coma while an agent is running.
	Auto         bool
	AgentRunning bool
}

type ProcessGroup struct {
	Name  string
	Count int
	Role  string
}

type VisibleNetworkInfo struct {
	SSID      string
	SignalPct int
	Dbm       int
	Band      string
	IsTarget  bool
	IsCurrent bool
}

type NetSnapshot struct {
	SSID          string
	SignalPct     int
	Dbm           int
	PingMS        int
	HoldInSec     int
	DiscordStatus string
	HotspotFound  bool
	Connected     bool
	TargetHotspot string
	Networks      []VisibleNetworkInfo
}

type PowerSnapshot struct {
	PlanName      string
	CPUCap        int
	CPULoadPct    int
	Uptime        string
	RateWatts     float64
	Charging      bool
	RemainingWh   float64
	FullChargeWh  float64
	DesignWh      float64
	HealthPct     int
	RemainingText string
	RAMUsedGB     float64
	RAMTotalGB    float64
	RAMUsedPct    int
}

type VitalsSnapshot struct {
	Insight   string
	InComa    bool // Frozen is frozen now. Otherwise it is what Coma would freeze.
	Protected []ProcessGroup
	Frozen    []ProcessGroup
	Throttled []ProcessGroup
	Net       NetSnapshot
	Power     PowerSnapshot
}

type PromptItem struct {
	Agent     string
	Path      string
	Installed bool
	Outdated  bool // installed, but by an older version
	Err       string
	FixPrompt string
}

type SetupConfig struct {
	HotspotName    string
	DiscordWebhook string
}

type Options struct {
	DemoMode string
}

// Backend methods run off the UI goroutine, so they may be slow but must be safe to call concurrently.
type Backend interface {
	Status() StatusSnapshot
	InspectVitals(dryRun bool) VitalsSnapshot
	Enter(offline bool) error
	Thaw() error
	AutoEnabled() bool
	SetAuto(on bool) error
	LoadSetupConfig() (SetupConfig, bool)
	SaveSetupConfig(cfg SetupConfig) error
	ListWifiProfiles() []string
	TestDiscordBuzz(webhook string) error
	ListPrompts() []PromptItem
	InstallPrompt(agent string) (PromptItem, error)
	// InstallAllPrompts returns only the agents it tried, not those it skipped as unused.
	InstallAllPrompts() ([]PromptItem, error)
	UninstallPrompt(agent string) (PromptItem, error)
	CopyToClipboard(text string) error
}

// MaskWebhook hides the secret token portion of a Discord webhook URL.
func MaskWebhook(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	const marker = "/webhooks/"
	if idx := strings.Index(s, marker); idx >= 0 {
		return s[:idx+len(marker)] + "••••"
	}
	if len(s) <= 8 {
		return "••••"
	}
	return s[:8] + "••••"
}

// DemoBackend is a zero-mutation in-memory backend for --demo and visual smoke testing.
type DemoBackend struct {
	mu       sync.Mutex
	mode     string
	auto     bool
	noAgent  bool
	cfg      SetupConfig
	hasCfg   bool
	prompts  []PromptItem
	lastClip string
}

// NewDemoBackend starts in the given mode. "auto" is normal mode with Auto already on.
func NewDemoBackend(initialMode string) *DemoBackend {
	auto := initialMode == "auto"
	switch initialMode {
	case "":
		initialMode = "coma"
	case "auto":
		initialMode = "normal"
	}
	return &DemoBackend{
		mode: initialMode,
		auto: auto,
		cfg: SetupConfig{
			HotspotName:    "Pixel_HS",
			DiscordWebhook: "https://discord.com/api/webhooks/demo/secret",
		},
		hasCfg: true,
		prompts: []PromptItem{
			{Agent: "claude", Path: `~/.claude/CLAUDE.md`, Installed: true},
			{Agent: "codex", Path: `~/.codex/AGENTS.md`, Installed: true},
			{Agent: "antigravity", Path: `~/.gemini/AGENTS.md`, Installed: false},
			{Agent: "opencode", Path: `~/.config/opencode/AGENTS.md`, Installed: false},
			{Agent: "project", Path: `./AGENTS.md`, Installed: true},
			{Agent: "copilot", Path: `~/.copilot/copilot-instructions.md`, Installed: false},
		},
	}
}

func (d *DemoBackend) Status() StatusSnapshot {
	d.mu.Lock()
	defer d.mu.Unlock()
	st := d.modeStatus()
	st.BatteryCritical = 10
	st.Auto = d.auto
	st.AgentRunning = !d.noAgent
	if d.cfg.HotspotName == "" {
		st.Hotspot = "off"
	}
	return st
}

func (d *DemoBackend) modeStatus() StatusSnapshot {
	switch d.mode {
	case "deep-coma":
		return StatusSnapshot{Mode: "deep-coma", Battery: 16, BatteryLife: "52m", Frozen: 14, Slowed: 46, CPUCap: 15, Hotspot: "weak", Why: "deep-coma: light browser only, close in 60s or reaped"}
	case "critical":
		return StatusSnapshot{Mode: "critical", Battery: 9, BatteryLife: "24m", Frozen: 14, Slowed: 46, CPUCap: 15, Hotspot: "missing", Why: "battery critical: preparing clean hibernate"}
	case "normal":
		return StatusSnapshot{Mode: "normal", Battery: 84, BatteryLife: "4h 18m", Frozen: 0, Slowed: 0, CPUCap: 100, Hotspot: "ok", Why: "standby — lid open"}
	default:
		return StatusSnapshot{Mode: "coma", Battery: 78, BatteryLife: "5h 05m", Frozen: 14, Slowed: 55, CPUCap: 25, Hotspot: "ok", Why: "coma active (demo)"}
	}
}

func (d *DemoBackend) InspectVitals(dryRun bool) VitalsSnapshot {
	d.mu.Lock()
	defer d.mu.Unlock()
	insight := "14 Bloat asleep · hold-ping in 42s"
	cpuCap := 25
	cpuLoad := 14
	plan := "Coma"
	rateW := -7.8
	remWh := 37.4
	fullWh := 48.0
	designWh := 54.0
	health := 89
	remText := "5h 05m"
	uptime := "2h 14m"
	if dryRun || d.mode == "normal" {
		insight = "14 Bloat would freeze"
		if dryRun {
			insight = "Dry-run preview · 0 processes touched"
		}
		uptime = ""
		cpuCap = 100
		cpuLoad = 28
		plan = "Balanced"
		rateW = -12.4
		remWh = 40.3
		remText = "4h 18m"
	} else if d.mode == "deep-coma" {
		insight = "Deep Coma · text-only · 1 quick snap max"
		cpuCap = 15
		cpuLoad = 9
		rateW = -6.2
		remWh = 7.7
		remText = "52m"
	} else if d.mode == "critical" {
		insight = "Critical floor · thawing before hibernate"
		cpuCap = 15
		cpuLoad = 11
		rateW = -8.4
		remWh = 4.3
		remText = "24m"
	}
	return VitalsSnapshot{
		Insight: insight,
		InComa:  !dryRun && d.mode != "normal",
		Protected: []ProcessGroup{
			{Name: "wt.exe", Count: 1, Role: "terminal"},
			{Name: "claude.exe", Count: 1, Role: "agent"},
			{Name: "node.exe", Count: 2, Role: "descendant"},
		},
		Frozen: []ProcessGroup{
			{Name: "Canva.exe", Count: 6, Role: "bloat"},
			{Name: "Notion.exe", Count: 5, Role: "bloat"},
			{Name: "Obsidian.exe", Count: 3, Role: "bloat"},
		},
		Throttled: []ProcessGroup{
			{Name: "chrome.exe", Count: 8, Role: "EcoQoS"},
			{Name: "Discord.exe", Count: 1, Role: "EcoQoS"},
			{Name: "Spotify.exe", Count: 1, Role: "EcoQoS"},
		},
		Net: NetSnapshot{
			SSID:          d.cfg.HotspotName,
			SignalPct:     84,
			Dbm:           -58,
			PingMS:        24,
			HoldInSec:     42,
			DiscordStatus: "armed (0/1)",
			HotspotFound:  true,
			Connected:     true,
			TargetHotspot: d.cfg.HotspotName,
			Networks: []VisibleNetworkInfo{
				{SSID: d.cfg.HotspotName, SignalPct: 84, Dbm: -58, Band: "5 GHz", IsTarget: true, IsCurrent: true},
				{SSID: "Campus-WiFi", SignalPct: 68, Dbm: -66, Band: "5 GHz"},
				{SSID: "eduroam", SignalPct: 52, Dbm: -74, Band: "2.4 GHz"},
			},
		},
		Power: PowerSnapshot{
			PlanName:      plan,
			CPUCap:        cpuCap,
			CPULoadPct:    cpuLoad,
			Uptime:        uptime,
			RateWatts:     rateW,
			Charging:      false,
			RemainingWh:   remWh,
			FullChargeWh:  fullWh,
			DesignWh:      designWh,
			HealthPct:     health,
			RemainingText: remText,
			RAMUsedGB:     11.4,
			RAMTotalGB:    16.0,
			RAMUsedPct:    71,
		},
	}
}

func (d *DemoBackend) setMode(mode string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.mode = mode
}

func (d *DemoBackend) Enter(offline bool) error {
	d.setMode("coma")
	return nil
}

func (d *DemoBackend) Thaw() error {
	d.setMode("normal")
	return nil
}

func (d *DemoBackend) AutoEnabled() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.auto
}

func (d *DemoBackend) SetAuto(on bool) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.auto = on
	return nil
}

func (d *DemoBackend) LoadSetupConfig() (SetupConfig, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.cfg, d.hasCfg
}

func (d *DemoBackend) SaveSetupConfig(cfg SetupConfig) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.cfg = cfg
	d.hasCfg = true
	return nil
}

func (d *DemoBackend) ListWifiProfiles() []string {
	return []string{
		"Pixel_HS",
		"Campus-WiFi",
		"Home-5G",
		"eduroam",
		"Library-Guest",
		"CoffeeShop_5G",
		"iPhone_Hotspot",
		"Studio-Mesh",
	}
}

func (d *DemoBackend) TestDiscordBuzz(webhook string) error {
	if strings.TrimSpace(webhook) == "" {
		return fmt.Errorf("webhook URL is empty")
	}
	return nil
}

func (d *DemoBackend) ListPrompts() []PromptItem {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := make([]PromptItem, len(d.prompts))
	copy(out, d.prompts)
	return out
}

func (d *DemoBackend) InstallPrompt(agent string) (PromptItem, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	for i := range d.prompts {
		if d.prompts[i].Agent == agent {
			d.prompts[i].Installed = true
			d.prompts[i].Outdated = false
			d.prompts[i].Err = ""
			d.prompts[i].FixPrompt = ""
			return d.prompts[i], nil
		}
	}
	return PromptItem{}, fmt.Errorf("unknown agent %q", agent)
}

func (d *DemoBackend) InstallAllPrompts() ([]PromptItem, error) {
	d.mu.Lock()
	for i := range d.prompts {
		d.prompts[i].Installed = true
		d.prompts[i].Outdated = false
		d.prompts[i].Err = ""
	}
	d.mu.Unlock()
	return d.ListPrompts(), nil
}

func (d *DemoBackend) UninstallPrompt(agent string) (PromptItem, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	for i := range d.prompts {
		if d.prompts[i].Agent == agent {
			d.prompts[i].Installed = false
			return d.prompts[i], nil
		}
	}
	return PromptItem{}, fmt.Errorf("unknown agent %q", agent)
}

func (d *DemoBackend) CopyToClipboard(text string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.lastClip = text
	return nil
}
