package freeze

import "testing"

func TestIsAgent(t *testing.T) {
	yes := []string{
		"claude.exe", "CLAUDE.EXE", " codex ", "opencode.exe", "opencode-pty.exe", "Antigravity.exe", "openclaw.exe",
		"T3 Code.exe", "t3-code.exe", "T3 Code (Beta).exe", "T3 Code (Nightly).exe", "Code.exe", "Code - Insiders.exe",
		"Cursor.exe", "Windsurf.exe", "Zed.exe", "Kiro.exe", "Trae.exe", "droid.exe", "crush.exe", "coma.exe",
		"agy.exe", "vibe.exe", "vibe-acp.exe", "TokenShare.exe", "claude-agent-acp.exe",
	}
	for _, n := range yes {
		if !IsAgent(n) {
			t.Errorf("%q should be an agent", n)
		}
	}
	for _, n := range []string{"", "chrome.exe", "node.exe", "codec.exe", "claudette.exe", "Discord.exe", "ampere.exe", "vibes.exe"} {
		if IsAgent(n) {
			t.Errorf("%q should not be an agent", n)
		}
	}
}

func TestIsBrowser(t *testing.T) {
	for _, n := range []string{"chrome.exe", "MSEDGE.EXE", "firefox", "brave.exe", "opera.exe", "vivaldi.exe", "Arc.exe", "zen.exe", "librewolf.exe", "chromium.exe"} {
		if !IsBrowser(n) {
			t.Errorf("%q should be a browser", n)
		}
	}
	for _, n := range []string{"", "msedgewebview2.exe", "chromedriver.exe", "Discord.exe"} {
		if IsBrowser(n) {
			t.Errorf("%q should not be a browser", n)
		}
	}
}
