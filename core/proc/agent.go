package proc

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"golang.org/x/sys/windows"

	"clamshell/core/freeze"
)

// HasAgent decides whether closing the lid keeps the laptop awake.
//
// The rule: only a process that can itself be doing agent work counts.
//   - Agent CLIs count while they run, by exe name or as a node/bun/python script.
//     An agent waiting at its prompt looks the same as a busy one, so it counts too.
//   - Agent-first apps (Antigravity, Cursor, Windsurf, Trae, Kiro) run their agent inside the
//     app. Antigravity counts only while it writes to its conversations. The others count
//     while open, because where they store theirs has not been verified.
//   - Everything that merely hosts agents does not count by being open: T3 Code, VS Code, Zed,
//     TokenShare, and the Claude and ChatGPT desktop apps. The agents or sessions they run
//     do count.
//   - Always-on plumbing does not count: `opencode serve --service`, browser native
//     hosts, MCP servers and Coma itself.
func HasAgent(procs []Info) bool {
	home, _ := os.UserHomeDir()
	return hasAgent(procs, home, time.Now())
}

// quietAfter is how long an app's conversations may stay unchanged before its agent counts as idle.
const quietAfter = 30 * time.Minute

func hasAgent(procs []Info, home string, now time.Time) bool {
	apps := map[string]bool{} // conversation folders; each app has many processes
	for _, p := range procs {
		if !isWorkingAgent(p) {
			continue
		}
		dir := conversationDir(p.Name)
		if dir == "" {
			return true
		}
		apps[dir] = true
	}
	for dir := range apps {
		if home == "" || !unchangedSince(filepath.Join(home, dir), now.Add(-quietAfter)) {
			return true
		}
	}
	return false
}

// conversationDir returns where an app keeps its conversations, below the home folder, or ""
// when that is not known. "Antigravity IDE" uses .gemini\antigravity-ide, and so on.
func conversationDir(name string) string {
	n := freeze.NormName(name)
	if n != "antigravity" && !strings.HasPrefix(n, "antigravity ") {
		return ""
	}
	return filepath.Join(".gemini", strings.ReplaceAll(n, " ", "-"), "conversations")
}

// unchangedSince is false when the folder cannot be read: when unsure, the agent is working.
func unchangedSince(dir string, since time.Time) bool {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	var files []fs.FileInfo
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), "-shm") {
			continue // SQLite touches it for reading too
		}
		if info, err := e.Info(); err == nil {
			files = append(files, info)
		}
	}
	// Newest first, so that a working app is recognised after a file or two.
	slices.SortFunc(files, func(a, b fs.FileInfo) int { return b.ModTime().Compare(a.ModTime()) })
	for _, f := range files {
		if f.ModTime().After(since) {
			return false
		}
		if !strings.HasSuffix(f.Name(), "-wal") {
			continue
		}
		// The listing shows an old time while a file is held open, so ask the file itself.
		// Every change to a conversation goes through its -wal.
		now, err := os.Stat(filepath.Join(dir, f.Name()))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil || now.ModTime().After(since) {
			return false
		}
	}
	return true
}

var workingAgents = nameSet(`claude claude-code codex opencode opencode-cli gemini gemini-cli aider goose goosed
	amp droid crush copilot cursor-agent kiro-cli kiro-cli-chat grok qwen cline roo auggie kilo kilocode openhands
	openclaw agy vibe vibe-acp claude-agent-acp
	antigravity cursor windsurf trae kiro`)

var workingFamilies = []string{"antigravity ", "cursor ", "windsurf ", "trae ", "codex ", "opencode "}

func isWorkingAgent(p Info) bool {
	n := freeze.NormName(p.Name)
	if n == "tokenshare" || n == "tokenshare-connector" {
		// The app and tray stay out of the way; only a borrowed chat's connector counts.
		return isTokenShareConnector(p)
	}
	if !workingAgents[n] && !hasAnyPrefix(n, workingFamilies) && !isScriptAgent(p) && !isTokenShareConnector(p) {
		return false
	}
	path := strings.ToLower(p.ExePath)
	switch {
	case n == "claude" && containsAny(path, []string{`\windowsapps\claude_`, `\anthropicclaude\`}):
		return false // the desktop chat app; the Claude Code it starts lives elsewhere
	case n == "copilot" && strings.Contains(path, `\windowsapps\microsoft`):
		return false // the Windows assistant, not the GitHub CLI
	case isNativeHost(p):
		return false
	}
	args := splitArgs(p.CmdLine)
	if hasArg(args, "serve") && hasArg(args, "--service") {
		return false // shared opencode daemon: it outlives its clients, and each client is its own process
	}
	return !hasArg(args, "mcp-server") && !(hasArg(args, "mcp") && hasArg(args, "serve"))
}

// isAgentRuntime reports whether p must be protected as an agent, its host app or a companion.
func isAgentRuntime(p Info) bool {
	return !isNativeHost(p) && (freeze.IsAgent(p.Name) || isScriptAgent(p))
}

// Package folders of agents that run through node, bun or deno.
var agentPackages = []string{
	`\@anthropic-ai\claude-code\`, `\@openai\codex\`, `\@google\gemini-cli\`, `\opencode-ai\`,
	`\@sourcegraph\amp\`, `\@github\copilot\`, `\@qwen-code\qwen-code\`, `\@factory\cli\`,
	`\@augmentcode\auggie\`, `\@kilocode\cli\`, `\@charmland\crush\`, `\node_modules\cline\`,
	`\cursor-agent\`, `\@agentclientprotocol\claude-agent-acp\`,
}

var pythonAgents = nameSet(`aider aider-script.py aider-chat openhands`)

// isTokenShareConnector matches the ACP process T3 Code starts for a chat through a
// borrowed TokenShare plan. The app itself, and its tray and helper processes, do not count.
func isTokenShareConnector(p Info) bool {
	n := freeze.NormName(p.Name)
	if n != "tokenshare" && n != "tokenshare-connector" && n != "node" && n != "bun" && n != "deno" {
		return false
	}
	args := splitArgs(p.CmdLine)
	for i, a := range args {
		script := strings.ToLower(strings.ReplaceAll(a, "/", `\`))
		if script == `dist-app\shim.cjs` || strings.HasSuffix(script, `\dist-app\shim.cjs`) {
			return hasArg(args[i+1:], "--grant")
		}
	}
	return false
}

// isScriptAgent looks only at the script being run, never at its arguments: an MCP server
// or a build whose arguments mention an agent's folder is not that agent.
func isScriptAgent(p Info) bool {
	n := freeze.NormName(p.Name)
	python := n == "py" || strings.HasPrefix(n, "python")
	if !python && n != "node" && n != "bun" && n != "deno" {
		return false
	}
	script := scriptArg(splitArgs(p.CmdLine))
	if script == "" {
		return false
	}
	script = strings.ToLower(strings.ReplaceAll(script, "/", `\`))
	if python {
		return pythonAgents[freeze.NormName(script[strings.LastIndex(script, `\`)+1:])]
	}
	return containsAny(`\`+script+`\`, agentPackages)
}

var flagsWithValue = nameSet(`-r --require --import --loader --experimental-loader -c --conditions --env-file --title -w -x`)

func scriptArg(args []string) string {
	for i := 1; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "-m" && i+1 < len(args):
			return args[i+1]
		case a == "-e" || a == "-p" || a == "--eval" || a == "--print":
			return ""
		case flagsWithValue[strings.ToLower(a)]:
			i++
		case strings.HasPrefix(a, "-") || a == "run" || a == "x":
		default:
			return a
		}
	}
	return ""
}

// IsAutomationBrowser reports whether p is the main process of a browser that a tool such
// as Playwright or Puppeteer launched, as opposed to one the user opened.
func IsAutomationBrowser(p Info) bool {
	n := freeze.NormName(p.Name)
	if !freeze.IsBrowser(n) {
		return false
	}
	args := splitArgs(p.CmdLine)
	if hasFlag(args, "--type") || hasArg(args, "-contentproc") {
		return false
	}
	if n == "headless_shell" || n == "chrome-headless-shell" {
		return true
	}
	if hasFlag(args, "--headless") || hasFlag(args, "--remote-debugging-pipe") ||
		hasArg(args, "-headless") || hasArg(args, "-juggler-pipe") {
		return true
	}
	if port, ok := debugPort(args); ok && isZero(port) {
		return true // a random port, which only the tool that started it knows
	}
	for i, a := range args {
		a = strings.ToLower(a)
		dir, ok := strings.CutPrefix(a, "--user-data-dir=")
		if !ok && a == "-profile" && i+1 < len(args) {
			dir = strings.ToLower(args[i+1])
		}
		if containsAny(dir, []string{"playwright_", "ms-playwright", "puppeteer_dev_"}) {
			return true
		}
	}
	return false
}

// isRemoteControlled catches any app, Electron included, that a tool can be driving.
func isRemoteControlled(p Info) bool {
	args := splitArgs(p.CmdLine)
	_, port := debugPort(args)
	return port || hasFlag(args, "--remote-debugging-pipe")
}

// HasSharedDebugPort reports whether p listens on a fixed debugging port, so that any tool can
// attach to it, also after the one that started it is gone.
func HasSharedDebugPort(p Info) bool {
	port, ok := debugPort(splitArgs(p.CmdLine))
	return ok && !isZero(port)
}

// debugPort accepts what browsers do: one or two dashes, and in Firefox the port as the next
// argument or none at all. The port is "" when it was not given.
func debugPort(args []string) (port string, ok bool) {
	for i, a := range args {
		name, port, given := strings.Cut(strings.ToLower(a), "=")
		if name != "--remote-debugging-port" && name != "-remote-debugging-port" {
			continue
		}
		if !given && i+1 < len(args) && strings.Trim(args[i+1], "0123456789") == "" {
			port = args[i+1]
		}
		return port, true
	}
	return "", false
}

func isZero(port string) bool { return port != "" && strings.Trim(port, "0") == "" }

// isNativeHost matches the helper, and its cmd.exe wrapper, that a browser starts for an extension.
func isNativeHost(p Info) bool {
	if freeze.IsBrowser(p.Name) {
		return false
	}
	return containsAny(strings.ToLower(p.CmdLine), []string{"chrome-extension://", "--chrome-native-host"})
}

// isAgentBridge is a native host through which an agent can drive the user's own browser.
func isAgentBridge(p Info) bool {
	return isNativeHost(p) && containsAny(strings.ToLower(p.CmdLine), []string{"claude", "codex", "opencode"})
}

func splitArgs(cmd string) []string {
	if cmd == "" {
		return nil
	}
	args, err := windows.DecomposeCommandLine(cmd)
	if err != nil {
		return strings.Fields(cmd)
	}
	return args
}

func hasArg(args []string, want string) bool {
	for _, a := range args {
		if strings.EqualFold(a, want) {
			return true
		}
	}
	return false
}

// hasFlag matches --flag and --flag=value.
func hasFlag(args []string, flag string) bool {
	for _, a := range args {
		if a = strings.ToLower(a); a == flag || strings.HasPrefix(a, flag+"=") {
			return true
		}
	}
	return false
}

func containsAny(s string, subs []string) bool {
	for _, sub := range subs {
		if strings.Contains(s, sub) {
			return true
		}
	}
	return false
}

func hasAnyPrefix(s string, prefixes []string) bool {
	for _, p := range prefixes {
		if strings.HasPrefix(s, p) {
			return true
		}
	}
	return false
}

func nameSet(names string) map[string]bool {
	m := map[string]bool{}
	for _, n := range strings.Fields(names) {
		m[n] = true
	}
	return m
}
