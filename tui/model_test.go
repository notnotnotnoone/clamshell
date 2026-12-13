package tui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

func TestModelAutoRoutesToWizardWhenUnconfigured(t *testing.T) {
	b := NewDemoBackend("normal")
	b.cfg = SetupConfig{}
	b.hasCfg = false

	m := NewModel(b, Options{})
	m2, _ := m.Update(tea.WindowSizeMsg{Width: 120, Height: 35})
	view := m2.View()
	if !strings.Contains(view, "SETUP · 1/3") {
		t.Fatalf("expected unconfigured launch to open Setup Wizard, got:\n%s", view)
	}
}

func TestModelMinimalComaViewAndDrawerToggle(t *testing.T) {
	b := NewDemoBackend("coma")
	m := NewModel(b, Options{DemoMode: "coma"})
	tm, _ := m.Update(tea.WindowSizeMsg{Width: 120, Height: 35})

	closedView := tm.View()
	if !strings.Contains(closedView, "78%") {
		t.Fatalf("expected battery %% in closed view, got:\n%s", closedView)
	}
	if !strings.Contains(closedView, "v vitals · p prompts · s setup · q") {
		t.Fatalf("expected whisper footer in closed view, got:\n%s", closedView)
	}
	if strings.Contains(closedView, "PROTECTED WORKLOAD") {
		t.Fatalf("drawer should be hidden by default")
	}

	// Press 'v' to open drawer and step animation to completion.
	tm, _ = tm.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'v'}})
	for i := 0; i < 15; i++ {
		tm, _ = tm.Update(animTickMsg{})
	}
	openView := tm.View()
	if !strings.Contains(openView, "PROTECTED WORKLOAD") {
		t.Fatalf("expected drawer visible after [v], got:\n%s", openView)
	}

	// Press 't' to thaw -> mode becomes normal.
	tm, _ = tm.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'t'}})
	if b.Status().Mode != "normal" {
		t.Fatalf("expected Thaw to flip mode to normal, got %q", b.Status().Mode)
	}
}

func TestModelDryRunDoesNotEnterComa(t *testing.T) {
	b := NewDemoBackend("normal")
	m := NewModel(b, Options{DemoMode: "normal"})
	tm, _ := m.Update(tea.WindowSizeMsg{Width: 120, Height: 35})

	tm, _ = tm.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'d'}})
	for i := 0; i < 15; i++ {
		tm, _ = tm.Update(animTickMsg{})
	}
	if b.Status().Mode != "normal" {
		t.Fatalf("dry-run must not mutate mode to coma")
	}
	if !strings.Contains(tm.View(), "DRY-RUN") {
		t.Fatalf("expected DRY-RUN label in drawer, got:\n%s", tm.View())
	}
}
