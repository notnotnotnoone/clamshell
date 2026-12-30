package freeze

import "strings"

// Decision is what Coma does with one process. proc.Classify makes it.
type Decision string

const (
	Freeze   Decision = "freeze"
	Throttle Decision = "throttle" // slowed down, never suspended
	Skip     Decision = "skip"
)

// agentNames are coding agents, the editors and desktop apps that host them, and their
// companion processes. None of them may ever be frozen, even when another session owns them.
var agentNames = map[string]bool{
	"coma": true, "clamshell": true,

	"claude": true, "claude-code": true, "codex": true, "opencode": true, "opencode-cli": true,
	"gemini": true, "gemini-cli": true, "aider": true, "goose": true, "goosed": true, "amp": true,
	"droid": true, "crush": true, "copilot": true, "cursor-agent": true, "kiro-cli": true,
	"kiro-cli-chat": true, "grok": true, "qwen": true, "cline": true, "roo": true, "continue": true,
	"auggie": true, "kilo": true, "kilocode": true, "openhands": true, "openclaw": true,
	"agy": true, "vibe": true, "vibe-acp": true, "claude-agent-acp": true,

	"antigravity": true, "cursor": true, "windsurf": true, "trae": true, "kiro": true, "zed": true,
	"code": true, "code - insiders": true, "vscodium": true, "t3code": true, "t3-code": true,
	"chatgpt": true, "tokenshare": true,

	"opencode-pty": true, "studiomcp": true, "t3-resource-monitor": true, "sm-agent": true,
	"telemetry_agent": true, "copilot-language-server": true,
}

// agentFamilies cover builds that carry a channel in the name, such as "T3 Code (Nightly)".
var agentFamilies = []string{"t3 code", "opencode ", "antigravity ", "windsurf ", "cursor ", "trae ", "zed ", "codex ", "goose "}

// browserNames are web browsers. A frozen one breaks the next link anybody opens: the second
// instance finds the first not answering and kills it.
var browserNames = map[string]bool{
	"chrome": true, "chromium": true, "msedge": true, "firefox": true, "brave": true, "opera": true,
	"vivaldi": true, "arc": true, "zen": true, "librewolf": true, "waterfox": true, "floorp": true,
	"thorium": true, "palemoon": true, "mullvadbrowser": true, "duckduckgo": true, "comet": true,
	"dia": true, "helium": true, "whale": true, "browser": true, "maxthon": true, "iexplore": true,
	"headless_shell": true, "chrome-headless-shell": true,
}

// IsBrowser reports whether name is a web browser. The web views inside other apps are not.
func IsBrowser(name string) bool { return browserNames[NormName(name)] }

// NormName lower-cases an exe name and drops ".exe", so names compare the way users write them.
func NormName(name string) string {
	return strings.TrimSuffix(strings.ToLower(strings.TrimSpace(name)), ".exe")
}

// IsAgent reports whether name belongs to a coding agent, an app that hosts one, or a companion.
func IsAgent(name string) bool {
	n := NormName(name)
	if agentNames[n] {
		return true
	}
	for _, f := range agentFamilies {
		if strings.HasPrefix(n, f) {
			return true
		}
	}
	return false
}
