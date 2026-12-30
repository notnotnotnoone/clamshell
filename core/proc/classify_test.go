package proc

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"clamshell/core/freeze"
)

const (
	shellPID = 100
	selfPID  = 200
)

func win(name string) string { return filepath.Join(systemRoot(), "System32", name) }
func app(name string) string {
	return `C:\Program Files\` + strings.TrimSuffix(name, ".exe") + `\` + name
}

// desktop is explorer with coma running below it, plus the given processes in our session.
func desktop(procs ...Info) []Info {
	all := []Info{
		{PID: 0, Name: ""},
		{PID: 4, Name: "System"},
		{PID: 50, PPID: 4, Name: "services.exe", Created: 1},
		{PID: 60, PPID: 50, Name: "svchost.exe", ExePath: win("svchost.exe"), Created: 2},
		{PID: shellPID, Name: "explorer.exe", ExePath: filepath.Join(systemRoot(), "explorer.exe"), Session: 1, Created: 10},
		{PID: selfPID, PPID: shellPID, Name: "coma.exe", ExePath: app("coma.exe"), Session: 1, Created: 20, Console: true},
	}
	for _, p := range procs {
		if p.Session == 0 {
			p.Session = 1
		}
		if p.Created == 0 {
			p.Created = uint64(p.PID)
		}
		all = append(all, p)
	}
	return all
}

func gui(pid, ppid int, name string) Info {
	return Info{PID: pid, PPID: ppid, Name: name, ExePath: app(name)}
}

func cli(pid, ppid int, name string) Info {
	p := gui(pid, ppid, name)
	p.Console = true
	return p
}

func (p Info) args(s string) Info { p.CmdLine = `"` + p.ExePath + `" ` + s; return p }
func (p Info) at(path string) Info {
	p.ExePath = path
	return p
}

func decisions(procs []Info, r Rules) map[int]Verdict {
	m := map[int]Verdict{}
	for _, v := range Classify(procs, selfPID, r) {
		m[v.PID] = v
	}
	return m
}

func TestClassifySingleProcess(t *testing.T) {
	const f, th, s = freeze.Freeze, freeze.Throttle, freeze.Skip
	named := func(names ...string) (out []Info) {
		for _, n := range names {
			out = append(out, gui(1000, shellPID, n))
		}
		return out
	}
	cases := []struct {
		name  string
		want  freeze.Decision
		procs []Info
	}{
		{"desktop apps", f, named("steam.exe", "WhatsApp.Root.exe", "notion.exe", "TELEGRAM.EXE")},
		{"browsers are never frozen", th, named("chrome.exe", "msedge.exe", "Firefox.exe", "brave.exe", "opera.exe", "vivaldi.exe",
			"Arc.exe", "zen.exe", "librewolf.exe", "chromium.exe")},
		{"browser with a debugging port", th, []Info{
			gui(1000, shellPID, "chrome.exe").args(`--remote-debugging-port=9222`),
			gui(1000, 999, "msedge.exe").args(`--remote-debugging-port=9222`),
		}},
		{"fragile", th, named("Discord.exe", "DiscordSystemHelper.exe", "slack.exe", "Spotify.exe", "SpotifyLauncher.exe")},
		{"agent command lines", s, named("agy.exe", "vibe.exe", "vibe-acp.exe", "openclaw.exe")},
		{"updaters and installers", s, named("Update.exe", "GoogleUpdater.exe", "MicrosoftEdgeUpdate.exe", "Setup.exe", "vcredist-setup.exe",
			"Uninstall.exe", "ToolInstaller-2.1.exe")},
		{"calls and recording", s, named("Zoom.exe", "ms-teams.exe", "VooVMeetingApp.exe", "obs64.exe", "Medal.exe")},
		{"overlays", s, named("Spokenly.exe", "Overwolf.exe", "OverwolfHelper64.exe")},
		{"keys and vpn", s, named("ProtonPass.exe", "kleopatra.exe", "csc_ui.exe")},
		{"windowed script runtimes", s, named("pythonw.exe", "pythonw3.12.exe", "pyw.exe", "javaw.exe")},
		{"names that only look like an updater", f, named("upstate.exe", "startup.exe", "instagram.exe", "InstantMeal.exe")},
		{"started for automation", s, []Info{
			gui(1000, 60, "EXCEL.EXE").args(`/automation -Embedding`),
			gui(1000, 60, "WINWORD.EXE").args(`/Automation -Embedding`),
		}},
		{"embedding alone is an ordinary app", f, []Info{gui(1000, 60, "EXCEL.EXE").args(`-Embedding`)}},
		{"the user's own programs", s, []Info{
			gui(1000, shellPID, "bot.exe").at(`C:\code\bot\bot.exe`),
			gui(1000, shellPID, "bot.exe").at(`D:\bot.exe`),
			gui(1000, shellPID, "bot.exe").at(`C:\Users\u\Desktop\bot.exe`),
			gui(1000, shellPID, "bot.exe").at(`C:\code\Program Files\bot.exe`),
			gui(1000, shellPID, "chrome.exe").at(`C:\src\out\Default\chrome.exe`),
			gui(1000, shellPID, "app.exe").at(systemRoot() + `Fake\app.exe`),
		}},
		{"installed apps and games", f, []Info{
			gui(1000, shellPID, "app.exe").at(`d:\program files (x86)\app\app.exe`),
			gui(1000, shellPID, "app.exe").at(`C:\Users\u\AppData\Local\Programs\app\app.exe`),
			gui(1000, shellPID, "app.exe").at(`C:\Users\u\AppData\Roaming\app\app.exe`),
			gui(1000, shellPID, "game.exe").at(`E:\Games\steamapps\common\Game\game.exe`),
			gui(1000, shellPID, "steam.exe").at(`D:\Steam\steam.exe`),
			gui(1000, shellPID, "game.exe").at(`D:\Epic Games\Game\game.exe`),
		}},
		{"agents", s, named("claude.exe", "T3 Code (Beta).exe", "T3 Code (Nightly).exe", "Antigravity.exe", "Cursor.exe", "Code.exe", "ChatGPT.exe", "TokenShare.exe")},
		{"terminals", s, named("warp.exe", "wezterm-gui.exe", "alacritty.exe", "Tabby.exe", "Hyper.exe", "WindowsTerminal.exe", "OpenConsole.exe")},
		{"ides", s, named("idea64.exe", "pycharm64.exe", "devenv.exe", "RobloxStudioBeta.exe")},
		{"network", s, named("LetsPRO.exe", "wireguard.exe", "tailscale-ipn.exe", "openvpn-gui.exe", "NordVPN.exe", "ProtonVPN.Client.exe",
			"Cloudflare WARP.exe", "Clash Verge.exe", "clash-verge.exe", "v2rayN.exe", "cloudflared.exe", "ngrok.exe")},
		{"vm and models", s, named("Docker Desktop.exe", "com.docker.backend.exe", "wslhost.exe", "vmware-tray.exe", "ollama app.exe", "LM Studio.exe")},
		{"sync", s, named("GoogleDriveFS.exe", "OneDrive.exe", "OneDrive.Sync.Service.exe", "Dropbox.exe")},
		{"helpers", s, named("HotkeyP.exe", "AutoHotkey64.exe", "AutoHotkeyU64.exe", "Razer Synapse 3.exe", "TabTip.exe", "PowerToys.FancyZones.exe", "SurfaceApp.Desktop.exe")},
		{"remote", s, named("TeamViewer_Service.exe", "AnyDesk.exe", "parsecd.exe", "spacedeskServiceTray.exe")},
		{"keys and security", s, named("1Password.exe", "SecurityHealthSystray.exe", "avastui.exe")},
		{"core name anywhere", s, named("dwm.exe", "csrss.exe", "explorer.exe")},
		{"paths", s, []Info{
			gui(1000, shellPID, "notepad.exe").at(strings.ToUpper(win("notepad.exe"))),
			gui(1000, shellPID, "app.exe").at(""),
			gui(1000, shellPID, "electron.exe").at(`C:\code\x\node_modules\electron\dist\electron.exe`),
			gui(1000, shellPID, "game.exe").at(`C:\code\game\target\debug\game.exe`),
			gui(1000, shellPID, "WidgetBoard.exe").at(`C:\Program Files\WindowsApps\MicrosoftWindows.Client.WebExperience_1\WidgetBoard.exe`),
			gui(1000, shellPID, "helper.exe").at(`C:\Program Files (x86)\letsvpn\app-3\helper.exe`),
		}},
		{"near misses stay freezable", f, []Info{
			gui(1000, shellPID, "olk.exe").at(`C:\Program Files\WindowsApps\Microsoft.OutlookForWindows_1\olk.exe`),
		}},
		{"console programs", s, []Info{cli(1000, shellPID, "bash.exe"), cli(1000, shellPID, "node.exe"), cli(1000, shellPID, "git.exe"), cli(1000, 999, "grep.exe"), cli(1000, 999, "nohup.exe")}},
		{"driven by a tool", s, []Info{
			gui(1000, shellPID, "chrome.exe").args(`--headless=new`),
			gui(1000, 999, "chrome.exe").args(`--remote-debugging-port=0`),
			gui(1000, shellPID, "slack.exe").args(`--remote-debugging-port=9222`),
			gui(1000, 999, "msedge.exe").args(`--user-data-dir=C:\t\playwright_chromiumdev_profile-x`),
		}},
		{"other session", s, []Info{{PID: 1000, Name: "chrome.exe", ExePath: app("chrome.exe"), Session: 2}}},
		{"service helper", s, []Info{gui(1000, 50, "vendortray.exe")}},
		{"store app from svchost", f, []Info{gui(1000, 60, "WhatsApp.Root.exe")}},
	}
	for _, c := range cases {
		for _, p := range c.procs {
			if v := decisions(desktop(p), Rules{})[1000]; v.Decision != c.want {
				t.Errorf("%s: %s %s %s: want %s, got %s (%s)", c.name, p.Name, p.ExePath, p.CmdLine, c.want, v.Decision, v.Why)
			}
		}
	}
}

func TestClassifyTrees(t *testing.T) {
	const f, th, s = freeze.Freeze, freeze.Throttle, freeze.Skip
	webview := func(pid, ppid int) Info { return gui(pid, ppid, "msedgewebview2.exe") }
	cmd := func(pid, ppid int, args string) Info { return cli(pid, ppid, "cmd.exe").at(win("cmd.exe")).args(args) }
	cases := []struct {
		name  string
		procs []Info
		want  map[int]freeze.Decision
	}{
		{"app tree freezes as one",
			[]Info{gui(1000, shellPID, "notion.exe"), gui(1001, 1000, "notion.exe"), gui(1002, 1000, "notion.exe")},
			map[int]freeze.Decision{1000: f, 1001: f, 1002: f}},
		{"unknown terminal hosting an agent",
			[]Info{gui(1000, shellPID, "newterm.exe"), gui(1001, 1000, "newterm.exe"), cli(1002, 1001, "xsh.exe"), cli(1003, 1002, "claude.exe"),
				cli(1004, 1003, "node.exe"), gui(1005, 1004, "chrome.exe"), gui(1100, shellPID, "steam.exe")},
			map[int]freeze.Decision{1000: s, 1001: s, 1002: s, 1003: s, 1004: s, 1005: s, 1100: f}},
		{"agent found by command line",
			[]Info{gui(1000, shellPID, "newterm.exe"), cli(1001, 1000, "node.exe").args(`C:\n\node_modules\@openai\codex\bin\codex.js`), gui(1002, 1001, "chrome.exe")},
			map[int]freeze.Decision{1000: s, 1001: s, 1002: s}},
		{"editor tree with helpers",
			[]Info{gui(1000, shellPID, "Antigravity.exe"), cli(1001, 1000, "language_server.exe"), gui(1002, 1001, "whatever.exe")},
			map[int]freeze.Decision{1000: s, 1001: s, 1002: s}},
		{"app with a working console child stays whole",
			[]Info{gui(1000, shellPID, "studio.exe"), gui(1001, 1000, "studio.exe"), cli(1002, 1000, "ffmpeg.exe")},
			map[int]freeze.Decision{1000: s, 1001: s, 1002: s}},
		{"app with an unreadable child stays whole",
			[]Info{gui(1000, shellPID, "game.exe"), {PID: 1001, PPID: 1000, Name: "guard.exe"}},
			map[int]freeze.Decision{1000: s, 1001: s}},
		{"crash reporter does not hold an app back",
			[]Info{gui(1000, shellPID, "notion.exe"), gui(1001, 1000, "crashpad_handler.exe")},
			map[int]freeze.Decision{1000: f, 1001: s}},
		{"extension helper does not hold a browser back",
			[]Info{gui(1000, shellPID, "chrome.exe"), gui(1001, 1000, "chrome.exe"),
				cmd(1002, 1000, `/d /s /c "fdm.exe" chrome-extension://abc/ < \\.\pipe\chrome.nativeMessaging.in.1`), cli(1003, 1002, "fdm.exe").args(`chrome-extension://abc/`)},
			map[int]freeze.Decision{1000: th, 1001: th, 1002: s, 1003: s}},
		{"browser tree is never split",
			[]Info{gui(1000, shellPID, "steam.exe"), gui(1001, 1000, "firefox.exe"), gui(1002, 1001, "plugin-container.exe")},
			map[int]freeze.Decision{1000: th, 1001: th, 1002: th}},
		{"browser with a console helper is still slowed",
			[]Info{gui(1000, shellPID, "firefox.exe"), cli(1001, 1000, "host.exe")},
			map[int]freeze.Decision{1000: th, 1001: s}},
		{"helpers of a browser an agent may drive",
			[]Info{gui(1000, shellPID, "chrome.exe").args(`--remote-debugging-port=9222`), gui(1001, 1000, "chrome.exe"), gui(1002, 1000, "helper.exe")},
			map[int]freeze.Decision{1000: th, 1001: th, 1002: s}},
		{"unlisted browser with an agent bridge",
			[]Info{gui(1000, shellPID, "newbrowser.exe"), cli(1001, 1000, "claude.exe").args(`--chrome-native-host`)},
			map[int]freeze.Decision{1000: s, 1001: s}},
		{"browser an agent can drive is only slowed",
			[]Info{gui(1000, shellPID, "chrome.exe"), gui(1001, 1000, "chrome.exe"),
				cmd(1002, 1000, `/d /s /c "C:\x\Claude-NativeHost\chrome-native-host.exe" chrome-extension://abc/`),
				cli(1003, 1002, "claude.exe").args(`--chrome-native-host`)},
			map[int]freeze.Decision{1000: th, 1001: th, 1002: s, 1003: s}},
		{"fragile tree is never split",
			[]Info{gui(1000, shellPID, "Discord.exe"), gui(1001, 1000, "Discord.exe"), gui(1002, 1001, "chrome.exe")},
			map[int]freeze.Decision{1000: th, 1001: th, 1002: th}},
		{"vpn with a neutral child",
			[]Info{gui(1000, shellPID, "LetsPRO.exe"), webview(1001, 1000), webview(1002, 1001)},
			map[int]freeze.Decision{1000: s, 1001: s, 1002: s}},
		{"web view follows its app",
			[]Info{gui(1000, shellPID, "notes.exe"), webview(1001, 1000), webview(1002, 1001)},
			map[int]freeze.Decision{1000: f, 1001: f, 1002: f}},
		{"web view of a Windows component",
			[]Info{gui(1000, 60, "SearchHost.exe").at(win("SearchHost.exe")), webview(1001, 1000), webview(1002, 1001),
				gui(1010, shellPID, "PowerToys.exe"), webview(1011, 1010)},
			map[int]freeze.Decision{1000: s, 1001: s, 1002: s, 1011: s}},
		{"orphan web view", []Info{webview(1000, 999)}, map[int]freeze.Decision{1000: s}},
		{"hotkey tool starts separate apps",
			[]Info{gui(1000, shellPID, "HotkeyP.exe"), gui(1001, 1000, "steam.exe"), gui(1002, 1000, "warp.exe"), cli(1003, 1002, "claude.exe")},
			map[int]freeze.Decision{1000: s, 1001: f, 1002: s, 1003: s}},
		{"agent work below a hotkey script",
			[]Info{cli(1000, shellPID, "claude.exe"), gui(1001, 1000, "AutoHotkey64.exe"), gui(1002, 1001, "chrome.exe")},
			map[int]freeze.Decision{1000: s, 1001: s, 1002: s}},
		{"reused parent PID",
			[]Info{{PID: 1000, PPID: shellPID, Name: "claude.exe", ExePath: app("claude.exe"), Created: 9000}, gui(1001, 1000, "steam.exe")},
			map[int]freeze.Decision{1000: s, 1001: f}},
		{"parent cycle",
			[]Info{{PID: 1000, PPID: 1001, Name: "a.exe", ExePath: app("a.exe"), Created: 7}, {PID: 1001, PPID: 1000, Name: "b.exe", ExePath: app("b.exe"), Created: 7}},
			map[int]freeze.Decision{1000: f, 1001: f}},
	}
	for _, c := range cases {
		got := decisions(desktop(c.procs...), Rules{})
		for pid, want := range c.want {
			if got[pid].Decision != want {
				t.Errorf("%s: %d %s: want %s, got %s (%s)", c.name, pid, got[pid].Name, want, got[pid].Decision, got[pid].Why)
			}
		}
	}
}

func TestClassifyRules(t *testing.T) {
	const f, s = freeze.Freeze, freeze.Skip
	procs := desktop(
		gui(1000, shellPID, "chrome.exe"), gui(1001, 1000, "chrome.exe"),
		gui(1010, shellPID, "Discord.exe"),
		gui(1020, shellPID, "ollama app.exe"), cli(1021, 1020, "ollama.exe"),
		gui(1030, shellPID, "warp.exe"), cli(1031, 1030, "claude.exe"), gui(1032, 1031, "steam.exe"),
		gui(1040, shellPID, "notepad.exe").at(win("notepad.exe")),
		gui(1050, shellPID, "tabby.exe"),
		gui(1060, shellPID, "obs64.exe"), gui(1070, shellPID, "updater.exe"),
		gui(1080, shellPID, "bot.exe").at(`C:\code\bot\bot.exe`),
	)
	cases := []struct {
		name string
		r    Rules
		want map[int]freeze.Decision
	}{
		{"never, any spelling", Rules{NeverFreeze: []string{" CHROME ", "discord.EXE", ""}}, map[int]freeze.Decision{1000: s, 1001: s, 1010: s}},
		{"always beats caution and takes the subtree", Rules{AlwaysFreeze: []string{"Discord", "Ollama App.exe", "tabby", "chrome", "obs64", "updater", "bot"}},
			map[int]freeze.Decision{1000: f, 1001: f, 1010: f, 1020: f, 1021: f, 1050: f, 1060: f, 1070: f, 1080: f}},
		{"always never beats agents, their hosts, their children, Windows or us",
			Rules{AlwaysFreeze: []string{"warp", "claude", "steam", "notepad", "explorer", "coma", "System"}},
			map[int]freeze.Decision{1030: s, 1031: s, 1032: s, 1040: s, shellPID: s, selfPID: s, 4: s}},
		{"never wins over always", Rules{NeverFreeze: []string{"chrome"}, AlwaysFreeze: []string{"chrome.exe"}}, map[int]freeze.Decision{1000: s, 1001: s}},
	}
	for _, c := range cases {
		got := decisions(procs, c.r)
		for pid, want := range c.want {
			if got[pid].Decision != want {
				t.Errorf("%s: %d %s: want %s, got %s (%s)", c.name, pid, got[pid].Name, want, got[pid].Decision, got[pid].Why)
			}
		}
	}
}

// Every agent root protects its whole tree, whatever the helpers are called.
func TestClassifyProtectsAgentTrees(t *testing.T) {
	claudeJS := `C:\n\node_modules\@anthropic-ai\claude-code\cli.js`
	procs := []Info{
		{PID: shellPID, Name: "explorer.exe", ExePath: `C:\Windows\explorer.exe`},
		{PID: 150, PPID: shellPID, Name: "pwsh.exe", ExePath: `C:\Program Files\PowerShell\7\pwsh.exe`},
		{PID: selfPID, PPID: 150, Name: "coma.exe", ExePath: `C:\projects\clamshell\coma.exe`},
		{PID: 301, PPID: 150, Name: "node.exe", ExePath: `C:\Program Files\nodejs\node.exe`},
		{PID: 302, PPID: 150, Name: "viewer.exe", ExePath: app("viewer.exe")},
		{PID: 400, PPID: shellPID, Name: "chrome.exe", ExePath: `C:\Program Files\Google\Chrome\Application\chrome.exe`},
		{PID: 500, PPID: shellPID, Name: "Discord.exe", ExePath: `C:\Users\u\AppData\Local\Discord\Discord.exe`},
		{PID: 510, PPID: shellPID, Name: "notion.exe", ExePath: app("notion.exe")},
		{PID: 600, PPID: shellPID, Name: "Antigravity.exe", ExePath: `C:\Users\u\AppData\Local\Programs\antigravity\Antigravity.exe`},
		{PID: 601, PPID: 600, Name: "language_server.exe", ExePath: `C:\Users\u\AppData\Local\Programs\antigravity\resources\bin\language_server.exe`},
		{PID: 700, PPID: shellPID, Name: "claude.exe", ExePath: `C:\Users\u\.local\bin\claude.exe`},
		{PID: 701, PPID: 700, Name: "node.exe", ExePath: `C:\Program Files\nodejs\node.exe`},
		{PID: 702, PPID: 701, Name: "notion.exe", ExePath: app("notion.exe")},
		{PID: 703, PPID: 701, Name: "chrome.exe", ExePath: app("chrome.exe")},
		cli(800, 999, "node.exe").args(claudeJS + ` -p hi`),
		{PID: 801, PPID: 800, Name: "Discord.exe", ExePath: app("Discord.exe")},
		{PID: 802, PPID: 801, Name: "notion.exe", ExePath: app("notion.exe")},
	}
	got := decisions(procs, Rules{})
	for pid, want := range map[int]freeze.Decision{selfPID: freeze.Skip, 150: freeze.Skip, 301: freeze.Skip, 302: freeze.Skip,
		400: freeze.Throttle, 500: freeze.Throttle, 510: freeze.Freeze} {
		if got[pid].Decision != want {
			t.Errorf("%d %s: want %s, got %s (%s)", pid, got[pid].Name, want, got[pid].Decision, got[pid].Why)
		}
	}
	for _, pid := range []int{600, 601, 700, 701, 702, 703, 800, 801, 802} {
		if !got[pid].Protected() {
			t.Errorf("%d %s must be protected as agent work, got %s (%s)", pid, got[pid].Name, got[pid].Decision, got[pid].Why)
		}
	}
}

func TestClassifyProtectsTokenShare(t *testing.T) {
	helper := `C:\Users\u\.tokenshare\tools\claude\0.120.1\node_modules\@agentclientprotocol\claude-agent-acp\dist\index.js`
	procs := desktop(
		gui(900, shellPID, "TokenShare.exe").at(`C:\Users\u\AppData\Local\Programs\TokenShare\TokenShare.exe`),
		cli(901, 900, "node.exe").at(`C:\Program Files\nodejs\node.exe`).args(helper),
		cli(902, 901, "claude.exe").at(`C:\Users\u\.tokenshare\tools\claude\0.120.1\node_modules\@anthropic-ai\claude-code\bin\claude.exe`),
		gui(903, 900, "workerd.exe"),
	)
	got := decisions(procs, Rules{})
	for _, pid := range []int{900, 901, 902, 903} {
		if !got[pid].Protected() {
			t.Errorf("%d %s must be protected as TokenShare work, got %s (%s)", pid, got[pid].Name, got[pid].Decision, got[pid].Why)
		}
	}
}

func TestClassifySkipsEverythingWithoutOwnSession(t *testing.T) {
	for _, v := range Classify([]Info{gui(1000, 0, "chrome.exe")}, selfPID, Rules{}) {
		if v.Decision != freeze.Skip {
			t.Fatalf("want skip, got %+v", v)
		}
	}
}

func TestHasAgent(t *testing.T) {
	store := `C:\Program Files\WindowsApps\Claude_1_x64__pzs8\app\claude.exe`
	node := func(args string) Info { return cli(1000, shellPID, "node.exe").args(args) }
	cases := []struct {
		name string
		p    Info
		want bool
	}{
		{"claude cli", cli(1, 0, "claude.exe").args("--resume x"), true},
		{"claude desktop", gui(1, 0, "claude.exe").at(store), false},
		{"claude code started by the desktop app", cli(1, 0, "claude.exe").at(`C:\Users\u\AppData\Roaming\Claude\claude-code\2.1\claude.exe`), true},
		{"claude native host", cli(1, 0, "claude.exe").args("--chrome-native-host"), false},
		{"claude as mcp server", cli(1, 0, "claude.exe").args("mcp serve"), false},
		{"codex", cli(1, 0, "codex.exe").args("exec hi"), true},
		{"opencode tui", cli(1, 0, "opencode.exe"), true},
		{"opencode for one app", cli(1, 0, "opencode.exe").args("serve --port 4096"), true},
		{"opencode shared daemon", cli(1, 0, "opencode.exe").args("serve --service"), false},
		{"opencode pty helper", cli(1, 0, "opencode-pty.exe").args("daemon"), false},
		{"antigravity cli", cli(1, 0, "agy.exe"), true},
		{"vibe", cli(1, 0, "vibe.exe"), true},
		{"vibe acp", cli(1, 0, "vibe-acp.exe"), true},
		{"openclaw", cli(1, 0, "openclaw.exe"), true},
		{"claude acp helper", cli(1, 0, "claude-agent-acp.exe"), true},
		{"claude acp helper script", node(`C:\Users\u\.tokenshare\tools\claude\0.120.1\node_modules\@agentclientprotocol\claude-agent-acp\dist\index.js --serve`), true},
		{"tokenshare alone", gui(1, 0, "TokenShare.exe"), false},
		{"tokenshare tray and renderer", gui(1, 0, "TokenShare.exe").args(`--type=renderer --user-data-dir=C:\Users\u\AppData\Roaming\TokenShare`), false},
		{"tokenshare cli command", cli(1, 0, "TokenShare.exe").args(`C:\Users\u\AppData\Local\Programs\TokenShare\resources\app\dist-app\cli.cjs doctor --json`), false},
		{"tokenshare borrowed chat connector", gui(1, 0, "TokenShare.exe").at(`C:\Users\u\AppData\Local\Programs\TokenShare\TokenShare.exe`).args(`"C:\Users\u\AppData\Local\Programs\TokenShare\resources\app\dist-app\shim.cjs" --grant ts-from-abc`), true},
		{"tokenshare connector run through node", node(`C:\Users\u\AppData\Local\Programs\TokenShare\resources\app\dist-app\shim.cjs --grant ts-from-abc`), true},
		{"cursor", gui(1, 0, "Cursor.exe"), true},
		{"t3 code alone", gui(1, 0, "T3 Code (Beta).exe"), false},
		{"vs code alone", gui(1, 0, "Code.exe"), false},
		{"chatgpt", gui(1, 0, "ChatGPT.exe"), false},
		{"windows copilot", gui(1, 0, "Copilot.exe").at(`C:\Program Files\WindowsApps\Microsoft.Copilot_1\Copilot.exe`), false},
		{"coma", cli(1, 0, "coma.exe"), false},
		{"node claude", node(`--no-warnings --require x.cjs C:/n/node_modules/@anthropic-ai/claude-code/cli.js -p hi`), true},
		{"node gemini through .bin", node(`"C:\a b\node_modules\.bin\\..\@google\gemini-cli\dist\index.js"`), true},
		{"npm installing an agent", node(`C:\n\node_modules\npm\bin\npm-cli.js i -g @openai/codex`), false},
		{"vite", node(`C:\code\opencode-ai-fork\node_modules\vite\bin\vite.js`), false},
		{"python aider", cli(1, 0, "python.exe").args(`-m aider --yes`), true},
		{"python aider script", cli(1, 0, "python3.12.exe").args(`C:\py\Scripts\aider.exe`), true},
		{"mcp server in an agent folder", cli(1, 0, "python.exe").args(`C:/Users/u/.gemini/plugins/server/mcp_server.py --data-dir=C:/Users/u/.gemini/antigravity`), false},
	}
	for _, c := range cases {
		if got := HasAgent([]Info{gui(9, 0, "chrome.exe"), c.p}); got != c.want {
			t.Errorf("%s: want %v, got %v", c.name, c.want, got)
		}
	}
}

func TestIdleAntigravityIsNotWorking(t *testing.T) {
	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	ago := func(d time.Duration) time.Time { return now.Add(-d) }
	app, ide := gui(1, 0, "Antigravity.exe"), gui(1, 0, "Antigravity IDE.exe")
	cases := []struct {
		name  string
		files map[string]time.Time // below .gemini
		procs []Info
		want  bool
	}{
		{"idle", map[string]time.Time{`antigravity\conversations\a.db`: ago(31 * time.Minute)}, []Info{app}, false},
		{"working", map[string]time.Time{`antigravity\conversations\a.db`: ago(9 * time.Hour), `antigravity\conversations\b.db-wal`: ago(29 * time.Minute)}, []Info{app}, true},
		{"only opened for reading", map[string]time.Time{`antigravity\conversations\a.db`: ago(9 * time.Hour), `antigravity\conversations\a.db-shm`: ago(time.Minute)}, []Info{app}, false},
		{"no folder", nil, []Info{app}, true},
		{"the IDE has its own folder", map[string]time.Time{`antigravity\conversations\a.db`: ago(time.Minute), `antigravity-ide\conversations\a.db`: ago(time.Hour)}, []Info{ide}, false},
		{"folder of the IDE is missing", map[string]time.Time{`antigravity\conversations\a.db`: ago(time.Hour)}, []Info{ide}, true},
		{"one of two apps works", map[string]time.Time{`antigravity\conversations\a.db`: ago(time.Hour), `antigravity-ide\conversations\a.db`: ago(time.Minute)}, []Info{app, ide}, true},
		{"agent in its terminal", map[string]time.Time{`antigravity\conversations\a.db`: ago(time.Hour)}, []Info{app, cli(2, 1, "claude.exe")}, true},
		{"not running", map[string]time.Time{`antigravity\conversations\a.db`: ago(time.Minute)}, []Info{gui(1, 0, "chrome.exe")}, false},
	}
	for _, c := range cases {
		home := t.TempDir()
		for name, at := range c.files {
			writeAged(t, filepath.Join(home, ".gemini", name), at)
		}
		if got := hasAgent(c.procs, home, now); got != c.want {
			t.Errorf("%s: want %v, got %v", c.name, c.want, got)
		}
	}
	if !hasAgent([]Info{app}, "", now) {
		t.Error("an unknown home folder must count as working")
	}
}

// Windows updates the time in a directory listing only when the file is closed, and
// Antigravity keeps its databases open.
func TestConversationHeldOpenCountsAsWorking(t *testing.T) {
	home, now := t.TempDir(), time.Now()
	wal := filepath.Join(home, `.gemini\antigravity\conversations\a.db-wal`)
	writeAged(t, wal, now.Add(-time.Hour))
	f, err := os.OpenFile(wal, os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	app := []Info{gui(1, 0, "Antigravity.exe")}
	if hasAgent(app, home, now) {
		t.Fatal("nothing was written yet")
	}
	if _, err := f.WriteString("step"); err != nil {
		t.Fatal(err)
	}
	if !hasAgent(app, home, now) {
		t.Fatal("a write to an open file was missed")
	}
}

func writeAged(t *testing.T, path string, at time.Time) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, at, at); err != nil {
		t.Fatal(err)
	}
}

func TestEveryWorkingAgentIsProtected(t *testing.T) {
	for n := range workingAgents {
		if !freeze.IsAgent(n) {
			t.Errorf("%s keeps the laptop awake but could be frozen", n)
		}
	}
	for _, f := range workingFamilies {
		if !freeze.IsAgent(f + "x") {
			t.Errorf("%q family keeps the laptop awake but could be frozen", f)
		}
	}
}

func TestIsAutomationBrowser(t *testing.T) {
	cases := []struct {
		p    Info
		want bool
	}{
		{gui(1, 0, "chrome.exe").args(`--headless`), true},
		{gui(1, 0, "chrome.exe").args(`--remote-debugging-pipe --user-data-dir=C:\x`), true},
		{gui(1, 0, "msedge.exe").args(`"--user-data-dir=C:\T e\puppeteer_dev_chrome_profile-1"`), true},
		{gui(1, 0, "firefox.exe").args(`-no-remote -headless -profile C:\T\playwright_firefoxdev_profile-1`), true},
		{cli(1, 0, "chrome-headless-shell.exe"), true},
		{gui(1, 0, "chrome.exe").args(`--remote-debugging-port=0`), true},
		{gui(1, 0, "chrome.exe").args(`--remote-debugging-port=9222`), false},
		{gui(1, 0, "chrome.exe").args(`--type=renderer --headless`), false},
		{gui(1, 0, "chrome.exe").args(`--profile-directory=Default https://x.dev/?q=--headless`), false},
		{gui(1, 0, "chrome.exe"), false},
		{cli(1, 0, "node.exe").args(`x.js --headless`), false},
	}
	for _, c := range cases {
		if got := IsAutomationBrowser(c.p); got != c.want {
			t.Errorf("%s: want %v, got %v", c.p.CmdLine, c.want, got)
		}
	}
}

func TestListDescribesThisProcess(t *testing.T) {
	for range 2 { // the second pass is served from the cache
		procs, err := List()
		if err != nil {
			t.Fatal(err)
		}
		me, ok := indexByPID(procs)[os.Getpid()]
		exe, _ := os.Executable()
		if !ok || !strings.EqualFold(me.ExePath, exe) || !me.Console || me.Created == 0 || me.CPU == 0 {
			t.Fatalf("bad self entry: %+v", me)
		}
		if !strings.Contains(me.CmdLine, "-test.") {
			t.Fatalf("command line not read: %q", me.CmdLine)
		}
	}
}

func TestConsoleSubsystem(t *testing.T) {
	if !isConsole(win("cmd.exe")) || isConsole(win("dwm.exe")) {
		t.Error("cmd.exe is a console program and dwm.exe is not")
	}
	if !isConsole(filepath.Join(t.TempDir(), "missing.exe")) {
		t.Error("an unreadable exe must count as console")
	}
}

func TestConsoleSubsystemIsNotRemembered(t *testing.T) {
	exe := filepath.Join(t.TempDir(), "updated.exe")
	for _, c := range []struct {
		from string
		want bool
	}{{"cmd.exe", true}, {"dwm.exe", false}} {
		b, err := os.ReadFile(win(c.from))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(exe, b, 0o644); err != nil {
			t.Fatal(err)
		}
		if got := isConsole(exe); got != c.want {
			t.Errorf("after %s was installed there: got %v", c.from, got)
		}
	}
}

func TestSharedDebugPort(t *testing.T) {
	cases := []struct {
		args string
		want bool
	}{
		{`--remote-debugging-port=9222`, true},
		{`--headless --remote-debugging-port=9333 --user-data-dir=C:\x`, true},
		{`-remote-debugging-port=9222`, true},
		{`--remote-debugging-port 9222`, true}, // Firefox
		{`--remote-debugging-port`, true},      // Firefox picks 9222
		{`--remote-debugging-port=0`, false},
		{`--remote-debugging-port 0`, false},
		{`--remote-debugging-pipe`, false},
		{`--headless`, false},
		{``, false},
	}
	for _, c := range cases {
		if got := HasSharedDebugPort(gui(1, 0, "chrome.exe").args(c.args)); got != c.want {
			t.Errorf("%q: want %v, got %v", c.args, c.want, got)
		}
	}
}
