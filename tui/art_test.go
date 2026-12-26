package tui

import (
	"strings"
	"testing"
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
