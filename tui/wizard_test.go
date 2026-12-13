package tui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

func TestWizardCompletesAndSavesConfig(t *testing.T) {
	b := NewDemoBackend("normal")
	b.cfg = SetupConfig{}
	b.hasCfg = false

	w := NewWizardModel(b)
	// Step 1: type hotspot name and press Enter.
	for _, r := range "MyPhone_HS" {
		w, _, _ = w.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	}
	w, _, done := w.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if done {
		t.Fatal("should not finish on step 1")
	}
	if !strings.Contains(w.View(ThemeForMode("normal")), "2/3") {
		t.Fatalf("expected step 2/3 after step 1, got:\n%s", w.View(ThemeForMode("normal")))
	}

	// Step 2: type webhook, send test buzz with Ctrl+B, then Enter to step 3.
	for _, r := range "https://discord.com/api/webhooks/1/tok" {
		w, _, _ = w.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	}
	w, _, _ = w.Update(tea.KeyMsg{Type: tea.KeyCtrlB})
	if !strings.Contains(w.View(ThemeForMode("normal")), "buzz sent") {
		t.Fatalf("expected buzz sent feedback, got:\n%s", w.View(ThemeForMode("normal")))
	}
	w, _, _ = w.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if !strings.Contains(w.View(ThemeForMode("normal")), "3/3") {
		t.Fatalf("expected step 3/3, got:\n%s", w.View(ThemeForMode("normal")))
	}

	// Step 3: press 's' to skip prompts, save, and finish.
	_, _, done = w.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'s'}})
	if !done {
		t.Fatal("expected wizard finished on step 3 's' skip")
	}
	saved, ok := b.LoadSetupConfig()
	if !ok || saved.HotspotName != "MyPhone_HS" {
		t.Fatalf("expected saved hotspot MyPhone_HS, got %+v ok=%v", saved, ok)
	}
}

func TestWizardValidationAndNavigation(t *testing.T) {
	b := NewDemoBackend("normal")
	b.cfg = SetupConfig{}
	b.hasCfg = false

	w := NewWizardModel(b)

	// Empty hotspot name should show validation error and stay on step 1/3.
	w, _, done := w.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if done {
		t.Fatal("should not finish on empty hotspot enter")
	}
	v := w.View(ThemeForMode("normal"))
	if !strings.Contains(v, "hotspot name is required") || !strings.Contains(v, "1/3") {
		t.Fatalf("expected validation error on step 1/3, got:\n%s", v)
	}

	// Up/Down cycles through detected Wi-Fi profiles.
	w, _, _ = w.Update(tea.KeyMsg{Type: tea.KeyDown})
	w, _, _ = w.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if !strings.Contains(w.View(ThemeForMode("normal")), "2/3") {
		t.Fatalf("expected step 2/3 after picking wifi profile, got:\n%s", w.View(ThemeForMode("normal")))
	}

	// Esc on step 2 goes back to step 1.
	w, _, done = w.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if done {
		t.Fatal("esc on step 2 should go back, not finish")
	}
	if !strings.Contains(w.View(ThemeForMode("normal")), "1/3") {
		t.Fatalf("expected step 1/3 after esc on step 2, got:\n%s", w.View(ThemeForMode("normal")))
	}

	// Esc on step 1 cancels without saving.
	_, _, done = w.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if !done {
		t.Fatal("expected esc on step 1 to cancel/finish")
	}
	if _, ok := b.LoadSetupConfig(); ok {
		t.Fatal("expected cancelled wizard not to save config")
	}
}
