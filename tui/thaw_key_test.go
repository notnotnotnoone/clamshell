package tui

import (
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

// Thaw is the way out, so Shift or Caps Lock must not disable it.
func TestCapitalTThaws(t *testing.T) {
	m := NewModel(NewDemoBackend("coma"), Options{DemoMode: "coma"})
	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'T'}})
	if cmd == nil {
		t.Fatal("expected 'T' to start a thaw")
	}
}
