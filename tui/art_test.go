package tui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

func TestClamshellFramesDistinct(t *testing.T) {
	open := ClamshellFrame(0, 0, false)
	mid := ClamshellFrame(1, 0, false)
	shut := ClamshellFrame(3, 1, true)
	if open == "" || mid == "" || shut == "" {
		t.Fatal("expected non-empty clamshell frames")
	}
	if open == shut {
		t.Fatal("expected open and shut clamshell frames to differ")
	}
	if !strings.Contains(shut, "z") && !strings.Contains(shut, "Z") {
		t.Errorf("expected sleeping shut frame to contain zZz indicator, got:\n%s", shut)
	}
}

func TestWordmarkByMode(t *testing.T) {
	for _, m := range []string{"normal", "coma", "deep-coma", "critical"} {
		w := Wordmark(m)
		if strings.TrimSpace(w) == "" {
			t.Errorf("empty wordmark for mode %q", m)
		}
	}
	if Wordmark("normal") == Wordmark("coma") {
		t.Error("expected normal and coma wordmarks to differ")
	}
}

func TestBatteryBar(t *testing.T) {
	got := BatteryBar(50, 10)
	if !strings.Contains(got, "50%") {
		t.Errorf("expected 50%% in %q", got)
	}
	if !strings.Contains(got, "━") || !strings.Contains(got, "─") {
		t.Errorf("expected thin bar glyphs in %q", got)
	}
	unk := BatteryBar(-1, 10)
	if !strings.Contains(unk, "--%") {
		t.Errorf("expected --%% for unknown battery, got %q", unk)
	}
	withLife := BatteryBarWithLife(84, 10, "4h 18m")
	if !strings.Contains(withLife, "84%") || !strings.Contains(withLife, "4h 18m") {
		t.Errorf("expected battery bar with remaining life, got %q", withLife)
	}
}

func TestRenderBackdropDimensions(t *testing.T) {
	for _, mode := range []string{"normal", "coma", "deep-coma", "critical"} {
		bg := RenderBackdrop(ThemeForMode(mode), 40, 12)
		lines := strings.Split(bg, "\n")
		if len(lines) != 12 {
			t.Errorf("mode %q: got %d lines want 12", mode, len(lines))
		}
	}
}

func TestCompositeCenterPreservesForeground(t *testing.T) {
	th := ThemeForMode("coma")
	bg := RenderBackdrop(th, 60, 20)
	fg := th.CardStyle(24).Render("COMA 78%")
	out := CompositeCenter(bg, fg, 60, 20)
	if !strings.Contains(out, "COMA 78%") {
		t.Errorf("expected foreground text preserved in composite output")
	}
	if len(strings.Split(out, "\n")) != 20 {
		t.Errorf("expected 20 output lines, got %d", len(strings.Split(out, "\n")))
	}
}

func TestRenderFloatingVitalsFitsAndShowsAllPanes(t *testing.T) {
	b := NewDemoBackend("normal")
	m := NewModel(b, Options{DemoMode: "normal"})
	tm, _ := m.Update(tea.WindowSizeMsg{Width: 110, Height: 34})
	tm, _ = tm.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'v'}})
	for i := 0; i < 15; i++ {
		tm, _ = tm.Update(animTickMsg{})
	}
	out := tm.View()
	lines := strings.Split(out, "\n")
	if len(lines) != 34 {
		t.Fatalf("expected 34 rows, got %d", len(lines))
	}
	for _, want := range []string{
		"4h 18m",
		"SYSTEM & POWER VITALS",
		"PROTECTED WORKLOAD",
		"VISIBLE NETWORKS",
		"Campus-WiFi",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("expected floating vitals view to contain %q", want)
		}
	}
}
