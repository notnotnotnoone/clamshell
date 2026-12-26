package proc

import (
	"strings"
	"sync"

	"golang.org/x/sys/windows"

	"clamshell/core/freeze"
)

// Verdict is what Coma does with one process, and why.
type Verdict struct {
	Info
	Decision freeze.Decision
	Why      string
}

// Rules are the user's overrides: exe names, with or without ".exe", in any case.
type Rules struct{ NeverFreeze, AlwaysFreeze []string }

type kind int

const (
	kindApp     kind = iota // desktop app, may be frozen
	kindFragile             // desktop app, may only be throttled
	kindBrowser             // always throttled, never frozen
	kindNeutral             // left running, says nothing about the rest of its tree
	kindUnsure              // left running, and its tree must not be frozen around it
	kindGuard               // left running together with its whole tree
)

type trait struct {
	kind   kind
	why    string
	locked bool // not even AlwaysFreeze may touch it
	border bool // an app tree ends here
	never  bool // matched NeverFreeze
}

// tree is one app: every process connected by parent links, up to the shell that started it.
type tree struct {
	guard, unsure    string
	fragile, browser bool
	driven           bool // an agent may be working through this browser
	never            bool
}

// Classify is the single place that decides what Coma freezes. When in doubt it skips.
// The result has one verdict per process, in the same order.
//
// The decision is made per app tree, because half a frozen tree hangs the other half.
func Classify(procs []Info, selfPID int, r Rules) []Verdict {
	out := make([]Verdict, len(procs))
	byPID := indexByPID(procs)
	self, ok := byPID[selfPID]
	if !ok {
		for i, p := range procs {
			out[i] = Verdict{p, freeze.Skip, "own session unknown"}
		}
		return out
	}

	never, always := ruleSet(r.NeverFreeze), ruleSet(r.AlwaysFreeze)
	traits := make(map[int]trait, len(procs))
	for _, p := range procs {
		traits[p.PID] = inspect(p, byPID, self, never)
	}
	agentLine := agentLineage(procs, byPID, selfPID)

	// parentInTree stops at tree borders, unlike parentOf.
	parentInTree := func(p Info) (Info, bool) {
		parent, ok := parentOf(byPID, p)
		if !ok || traits[p.PID].border || traits[parent.PID].border {
			return Info{}, false
		}
		return parent, true
	}
	rootOf := func(p Info) int {
		root, seen := p, map[int]bool{p.PID: true}
		for {
			parent, ok := parentInTree(root)
			if !ok || seen[parent.PID] {
				return root.PID
			}
			seen[parent.PID] = true
			root = parent
		}
	}

	trees := map[int]*tree{}
	roots := make([]int, len(procs))
	for i, p := range procs {
		roots[i] = rootOf(p)
		t := trees[roots[i]]
		if t == nil {
			t = &tree{}
			trees[roots[i]] = t
		}
		tr := traits[p.PID]
		t.never = t.never || tr.never
		t.driven = t.driven || isAgentBridge(p) || isRemoteControlled(p)
		switch {
		case tr.kind == kindGuard || agentLine[p.PID] != "":
			t.guard = p.Name
		case tr.kind == kindUnsure:
			t.unsure = p.Name
		case tr.kind == kindFragile:
			t.fragile = true
		case tr.kind == kindBrowser:
			t.browser = true
		}
	}

	forced := func(p Info) bool {
		seen := map[int]bool{}
		for ok := true; ok && !seen[p.PID]; p, ok = parentInTree(p) {
			if always[freeze.NormName(p.Name)] && !traits[p.PID].locked && agentLine[p.PID] == "" {
				return true
			}
			seen[p.PID] = true
		}
		return false
	}

	index := make(map[int]int, len(procs))
	for i, p := range procs {
		index[p.PID] = i
		tr, t := traits[p.PID], trees[roots[i]]
		v := Verdict{Info: p, Decision: freeze.Skip, Why: tr.why}
		switch {
		case tr.locked:
		case agentLine[p.PID] != "":
			v.Why = agentLine[p.PID]
		case !t.never && forced(p):
			v.Decision, v.Why = freeze.Freeze, "always-freeze rule"
		case tr.kind != kindApp && tr.kind != kindFragile && tr.kind != kindBrowser:
		case t.guard != "":
			v.Why = "same app tree as " + t.guard
		case tr.kind == kindBrowser:
			v.Decision, v.Why = freeze.Throttle, "browser, slowed instead of frozen"
		case t.driven:
			v.Why = "an agent can drive this browser"
		case t.fragile:
			v.Decision, v.Why = freeze.Throttle, "fragile app, slowed instead of frozen"
		case t.unsure != "":
			v.Why = "app depends on " + t.unsure
		case t.browser:
			v.Decision, v.Why = freeze.Throttle, "tied to a browser, slowed instead of frozen"
		default:
			v.Decision, v.Why = freeze.Freeze, "idle desktop app"
		}
		out[i] = v
	}

	// A web view is part of the app that shows it, even when that app is a Windows
	// component that says nothing about its tree.
	for i := range out {
		if out[i].Decision == freeze.Skip || !isWebView(out[i].Info) || forced(out[i].Info) {
			continue
		}
		host, ok := parentOf(byPID, out[i].Info)
		for hops := 0; ok && isWebView(host) && hops < len(procs); hops++ {
			host, ok = parentOf(byPID, host)
		}
		if !ok {
			out[i].Decision, out[i].Why = freeze.Skip, "web view of an unknown app"
		} else if out[index[host.PID]].Decision == freeze.Skip {
			out[i].Decision, out[i].Why = freeze.Skip, "web view of "+host.Name
		}
	}
	return out
}

// inspect looks at one process on its own. The order matters: the first match gives the reason.
func inspect(p Info, byPID map[int]Info, self Info, never map[string]bool) trait {
	name, path := freeze.NormName(p.Name), strings.ToLower(p.ExePath)
	inWindows := underSystemRoot(path)
	locked := path == "" || inWindows

	switch {
	case p.PID == self.PID:
		return trait{kind: kindGuard, why: "coma itself", locked: true}
	case p.PID <= 4 || shellHosts[name]:
		return trait{kind: kindNeutral, why: "core Windows process", locked: true, border: true}
	case coreNames[name]:
		return trait{kind: kindNeutral, why: "core Windows process", locked: true}
	case p.Session != self.Session:
		return trait{kind: kindNeutral, why: "another session", locked: true, border: true}
	case never[name]:
		return trait{kind: kindGuard, why: "never-freeze rule", locked: true, never: true}
	case isNativeHost(p):
		return trait{kind: kindNeutral, why: "browser extension helper", locked: locked}
	case isAgentRuntime(p):
		return trait{kind: kindGuard, why: whyAgent, locked: true}
	case launchers[name] || hasAnyPrefix(name, launcherPrefixes):
		return trait{kind: kindNeutral, why: "hotkey or shell helper", locked: locked, border: true}
	}
	for _, g := range guards {
		if g.names[name] || hasAnyPrefix(name, g.prefixes) || containsAny(name, g.contains) || containsAny(path, g.paths) {
			return trait{kind: kindGuard, why: g.why, locked: locked}
		}
	}
	switch {
	case crashHelpers[name]:
		return trait{kind: kindNeutral, why: "crash reporter", locked: locked}
	case path == "":
		return trait{kind: kindUnsure, why: "unknown path", locked: true}
	case p.Console:
		return trait{kind: kindUnsure, why: "console program", locked: locked}
	case inWindows:
		return trait{kind: kindNeutral, why: "part of Windows", locked: true}
	case strings.Contains(path, `\windowsapps\microsoft`) && !strings.Contains(path, `\microsoft.outlookforwindows_`):
		return trait{kind: kindNeutral, why: "part of Windows"}
	case isServiceHelper(p, byPID, self):
		return trait{kind: kindGuard, why: "helper of a Windows service"}
	case hasArg(splitArgs(p.CmdLine), "/automation"):
		return trait{kind: kindGuard, why: "started for automation"}
	case !isInstalled(path):
		return trait{kind: kindUnsure, why: "not in a folder for installed apps"}
	case IsAutomationBrowser(p):
		return trait{kind: kindGuard, why: "browser driven by a tool"}
	case freeze.IsBrowser(name):
		return trait{kind: kindBrowser}
	case isRemoteControlled(p):
		return trait{kind: kindGuard, why: "app driven by a tool"}
	case hasAnyPrefix(name, fragilePrefixes):
		return trait{kind: kindFragile}
	}
	return trait{kind: kindApp}
}

const (
	whyAgent   = "agent"
	whyHosts   = "hosts an agent"
	whyStarted = "started by an agent"
)

// Protected reports whether the process belongs to an agent's work, as opposed to being skipped
// for another reason.
func (v Verdict) Protected() bool {
	return v.Decision == freeze.Skip && (v.Why == whyAgent || v.Why == whyHosts || v.Why == whyStarted)
}

// agentLineage explains every PID that belongs to an agent or to us: the process itself,
// everything above it (the terminal that owns its pty) and everything below it.
func agentLineage(procs []Info, byPID map[int]Info, selfPID int) map[int]string {
	core := map[int]bool{selfPID: true}
	for _, p := range procs {
		if isAgentRuntime(p) {
			core[p.PID] = true
		}
	}
	line := make(map[int]string, len(core)*4)
	for pid := range core {
		line[pid] = whyAgent
	}
	for pid := range core {
		for up := range ancestors(byPID, pid) {
			if line[up] == "" {
				line[up] = whyHosts
			}
		}
	}
	for _, p := range procs {
		if line[p.PID] != "" {
			continue
		}
		cur, ok := p, true
		for hops := 0; ok && hops < len(procs) && !shellHosts[freeze.NormName(cur.Name)]; hops++ {
			if core[cur.PID] {
				line[p.PID] = whyStarted
				break
			}
			cur, ok = parentOf(byPID, cur)
		}
	}
	return line
}

// isServiceHelper is true for tray icons and agents that a driver or vendor service starts
// in our session. svchost is excluded because it also launches ordinary Store apps.
func isServiceHelper(p Info, byPID map[int]Info, self Info) bool {
	parent, ok := parentOf(byPID, p)
	return ok && parent.Session != self.Session && freeze.NormName(parent.Name) != "svchost"
}

// isInstalled is false for programs that are probably the user's own: a build, a bot, a script
// packed as an exe.
func isInstalled(lowerPath string) bool {
	if len(lowerPath) < 3 || lowerPath[1] != ':' {
		return false
	}
	return hasAnyPrefix(lowerPath[2:], installRoots) || containsAny(lowerPath, []string{`\appdata\`, `\steamapps\common\`})
}

func isWebView(p Info) bool { return freeze.NormName(p.Name) == "msedgewebview2" }

func ruleSet(names []string) map[string]bool {
	m := map[string]bool{}
	for _, n := range names {
		if n = freeze.NormName(n); n != "" {
			m[n] = true
		}
	}
	return m
}

var systemRoot = sync.OnceValue(func() string {
	dir, err := windows.GetSystemWindowsDirectory()
	if err != nil {
		return `c:\windows`
	}
	return strings.ToLower(strings.TrimRight(dir, `\`))
})

func underSystemRoot(lowerPath string) bool {
	return strings.HasPrefix(lowerPath, systemRoot()+`\`)
}
