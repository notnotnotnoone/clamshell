// Command coma keeps a Windows laptop's coding agents working with the lid shut.
package main

import (
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"clamshell/core/autostart"
	"clamshell/core/freeze"
	"clamshell/core/proc"
	"clamshell/tui"
)

const usage = `coma keeps your coding agent working while the laptop lid is shut.

  coma               open the app
  coma on            Auto: closing the lid on battery enters Coma while an agent runs
  coma off           stop doing that
  coma enter         enter Coma now (--offline: leave Wi-Fi alone)
  coma thaw          leave Coma now, also repairs anything left over
  coma status        what is going on (--json for programs)
  coma check         same as status --json, for agents
  coma dry-run       show what would be frozen, change nothing
  coma install-prompt --list | --agent <name|all-file-based> | --uninstall
  coma uninstall     turn Auto off and remove coma from this account
  coma version       print the version
`

// Flags each command takes. A typo must not run the command as if nothing was said.
var flags = map[string][]string{
	"tui": {"--demo"}, "on": {}, "off": {}, "enter": {"--offline", "--live", "--dry-run"},
	"exit": {}, "thaw": {}, "status": {"--json"}, "check": {"--json"}, "dry-run": {}, "uninstall": {},
}

// version is set by release builds with -ldflags "-X main.version=...".
var version = "dev"

func main() { os.Exit(run(os.Args[1:], os.Stdout, os.Stderr)) }

func run(args []string, out, errOut io.Writer) int {
	cmd := "tui"
	if len(args) > 0 && !strings.HasPrefix(args[0], "--demo") {
		cmd, args = strings.ToLower(args[0]), args[1:]
	}
	has := func(flag string) bool { return slices.Contains(args, flag) }
	fail := func(what string, err error) int {
		fmt.Fprintf(errOut, "%s: %v\n", what, err)
		return 1
	}
	if has("--help") || has("-h") {
		cmd = "help"
	}
	if known, checked := flags[cmd]; checked {
		for _, a := range args {
			name, _, _ := strings.Cut(a, "=")
			if strings.HasPrefix(a, "-") && !slices.Contains(known, name) {
				fmt.Fprintf(errOut, "coma %s does not know %s\n\n%s", cmd, a, usage)
				return 1
			}
		}
	}
	switch cmd {
	case "tui":
		return cmdTUI(args)
	case "on":
		if err := setAuto(true); err != nil {
			return fail("could not turn Auto on", err)
		}
		fmt.Fprintln(out, "Auto is on. On battery, with an agent running, just close the lid: it keeps working. Opening the lid wakes everything.")
	case "off":
		if err := setAuto(false); err != nil {
			return fail("could not turn Auto off", err)
		}
		if _, active := newEngine(statePath()).Current(); active {
			fmt.Fprintln(out, "Auto is off. Coma is still on until you open the lid or run `coma thaw`.")
			break
		}
		fmt.Fprintln(out, "Auto is off. Closing the lid does what Windows is set to do.")
	case "enter":
		if has("--dry-run") {
			return cmdDryRun(out, errOut)
		}
		if err := requestEnter(has("--offline")); err != nil {
			return fail("Coma did not start", err)
		}
		fmt.Fprintf(out, "Coma is on, %d apps frozen. Opening the lid wakes everything, or run `coma thaw`.\n", readStatus().Frozen)
	case "exit", "thaw":
		rep, err := requestThaw()
		for _, w := range rep.Warnings {
			fmt.Fprintln(errOut, "note:", w)
		}
		if err != nil {
			return fail("thaw", err)
		}
		fmt.Fprintln(out, "Thawed. Everything is back to normal.")
	case "status":
		return cmdStatus(out, has("--json"))
	case "check":
		return cmdStatus(out, true)
	case "dry-run":
		return cmdDryRun(out, errOut)
	case "install-prompt":
		return cmdInstallPrompt(args)
	case "uninstall":
		if err := uninstall(); err != nil {
			return fail("uninstall", err)
		}
		fmt.Fprintln(out, "Removed. Your settings are still in", dataDir())
	case "host":
		return cmdHost()
	case "guard":
		return cmdGuard(args)
	case "version", "--version", "-v":
		fmt.Fprintln(out, "coma", version)
	case "help", "-h", "--help", "/?":
		fmt.Fprint(out, usage)
	default:
		fmt.Fprintf(errOut, "unknown command %q\n\n%s", cmd, usage)
		return 1
	}
	return 0
}

func uninstall() error {
	if err := autostart.Disable(); err != nil {
		return err
	}
	if _, err := requestThaw(); err != nil {
		return err
	}
	if err := stopHost(); err != nil {
		return err
	}
	return autostart.Uninstall()
}

func classifyNow(rules proc.Rules) ([]proc.Info, []proc.Verdict, error) {
	procs, err := proc.List()
	if err != nil {
		return nil, nil, err
	}
	return procs, proc.Classify(procs, os.Getpid(), rules), nil
}

func cmdDryRun(out, errOut io.Writer) int {
	procs, verdicts, err := classifyNow(loadConfig().rules())
	if err != nil {
		fmt.Fprintln(errOut, "list processes:", err)
		return 1
	}
	printDryRun(out, verdicts, proc.HasAgent(procs))
	return 0
}

func printDryRun(out io.Writer, verdicts []proc.Verdict, agent bool) {
	type line struct{ name, why string }
	for _, d := range []struct {
		decision freeze.Decision
		title    string
	}{{freeze.Freeze, "FREEZE"}, {freeze.Throttle, "SLOW DOWN"}, {freeze.Skip, "LEAVE ALONE"}} {
		counts := map[line]int{}
		total := 0
		for _, v := range verdicts {
			if v.Decision == d.decision {
				counts[line{v.Name, v.Why}]++
				total++
			}
		}
		lines := make([]line, 0, len(counts))
		for l := range counts {
			lines = append(lines, l)
		}
		slices.SortFunc(lines, func(a, b line) int {
			return strings.Compare(strings.ToLower(a.name+a.why), strings.ToLower(b.name+b.why))
		})
		fmt.Fprintf(out, "%s (%d)\n", d.title, total)
		for _, l := range lines {
			fmt.Fprintf(out, "  %3dx %-34s %s\n", counts[l], l.name, l.why)
		}
		fmt.Fprintln(out)
	}
	if agent {
		fmt.Fprintln(out, "An agent is running, so with Auto on, closing the lid on battery enters Coma.")
	} else {
		fmt.Fprintln(out, "No agent is running, so closing the lid does what Windows is set to do.")
	}
}

func parseDemoFlag(args []string) string {
	for i, a := range args {
		if a == "--demo" && i+1 < len(args) {
			return args[i+1]
		}
		if v, ok := strings.CutPrefix(a, "--demo="); ok {
			return v
		}
	}
	return ""
}

func cmdTUI(args []string) int {
	demo := parseDemoFlag(args)
	var b tui.Backend = prodTUIBackend{}
	if demo != "" {
		b = tui.NewDemoBackend(demo)
	} else {
		go tidyUp()
	}
	if err := tui.Run(b, tui.Options{DemoMode: demo}); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return 0
}

// tidyUp repairs whatever an earlier crash or an old version left behind when the app opens.
func tidyUp() {
	defer close(tidied)
	healLeftovers()
	if autostart.HostRunning() {
		return // it does the rest itself
	}
	if _, err := newEngine(statePath()).Recover(); err != nil {
		logf("clean up: %v", err)
	}
	ensureAutoHost()
}
