package freeze

import "strings"

// Decision is what Coma does with one PID.
type Decision string

const (
	Freeze   Decision = "freeze"
	Throttle Decision = "throttle" // EcoQoS only, no suspend
	Skip     Decision = "skip"
)

// Proc is minimal process info for eligibility. Pure logic, no syscalls.
type Proc struct {
	PID           int
	Name          string
	ExePath       string
	OwnedBySystem bool
	IsSelf        bool
	IsAncestor    bool // terminal/shell/agent lineage
	IsChild       bool // spawned by agent (Protected descendant)
}

var neverFreezeNames = map[string]bool{
	"dwm": true, "sihost": true, "csrss": true, "services": true,
	"lsass": true, "wininit": true, "svchost": true, "smss": true,
	"winlogon": true, "fontdrvhost": true, "system": true,
	"secure system": true, "registry": true, "memory compression": true,
	"lsaiso": true, "ngciso": true, "audiodg": true,
	"openconsole": true, "windowsterminal": true,
	"conhost": true, "cmd": true, "powershell": true, "pwsh": true,
	"wmiprvse": true, "dllhost": true, "taskhostw": true,
	"ctfmon": true, "spoolsv": true,
}

// Agent runtimes are never frozen even as siblings: killing another
// session's agent would be hostile in multi-agent 24/7 use.
var agentNames = map[string]bool{
	"coma": true, "opencode": true, "opencode-pty": true, "claude": true,
	"code": true, "cursor": true, "windsurf": true, "t3 code (beta)": true,
	"t3 code": true, "t3-code": true, "antigravity": true, "openclaw": true,
	"gemini": true, "grok": true, "aider": true, "cline": true, "roo": true,
	"copilot": true, "continue": true, "studiomcp": true,
	"t3-resource-monitor": true, "sm-agent": true, "telemetry_agent": true,
}

// IsAgent reports whether name matches a known coding-agent or companion runtime.
func IsAgent(name string) bool {
	norm := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(name), ".exe"))
	return agentNames[norm]
}

// Fragile gets EcoQoS instead of suspend (Electron jank guard).
var fragile = map[string]bool{
	"slack": true, "discord": true, "spotify": true,
}

// Decide maps one proc to freeze/throttle/skip in normal Coma.
func Decide(p Proc, deepComa bool) (Decision, string) {
	name := strings.ToLower(strings.TrimSuffix(strings.ToLower(p.Name), ".exe"))
	if p.PID <= 4 || p.IsSelf || p.IsAncestor {
		return Skip, "protected lineage"
	}
	if p.OwnedBySystem {
		return Skip, "system owned"
	}
	if strings.HasPrefix(strings.ToLower(p.ExePath), `c:\windows\`) {
		return Skip, "windows core"
	}
	if agentNames[name] {
		return Skip, "agent runtime"
	}
	if neverFreezeNames[name] {
		return Skip, "never-freeze list"
	}
	if strings.TrimSpace(p.ExePath) == "" {
		return Skip, "unknown path fail-safe"
	}
	if p.IsChild {
		if deepComa {
			return Throttle, "deep coma descendant throttled"
		}
		return Skip, "protected descendant"
	}
	if fragile[name] {
		return Throttle, "fragile electron ecoqos"
	}
	return Freeze, "bloat"
}
