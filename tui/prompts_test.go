package tui

import (
	"errors"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

type failingPromptBackend struct {
	*DemoBackend
	clipErr error
}

func (f *failingPromptBackend) InstallPrompt(agent string) (PromptItem, error) {
	return PromptItem{
		Agent:     agent,
		Path:      "/readonly/AGENTS.md",
		Installed: false,
		Err:       "permission denied",
		FixPrompt: "Append coma managed block to /readonly/AGENTS.md",
	}, errors.New("permission denied")
}

func (f *failingPromptBackend) CopyToClipboard(text string) error {
	if f.clipErr != nil {
		return f.clipErr
	}
	return f.DemoBackend.CopyToClipboard(text)
}

func TestPromptsInstallAndCopyFixPrompt(t *testing.T) {
	demo := NewDemoBackend("normal")
	fb := &failingPromptBackend{DemoBackend: demo}
	m := NewPromptsModel(fb)

	// Press Enter on first item -> triggers failing install, surfaces fixPrompt.
	m, _, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	view := m.View(ThemeForMode("normal"), false)
	if !strings.Contains(view, "Copy fix prompt") && !strings.Contains(view, "copy fix prompt") {
		t.Fatalf("expected Copy fix prompt hint after failed install, got:\n%s", view)
	}

	// Press 'c' -> copies fix prompt to clipboard.
	m, _, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'c'}})
	if !strings.Contains(demo.lastClip, "Append coma managed block") {
		t.Fatalf("expected fix prompt copied to clipboard, got %q", demo.lastClip)
	}

	// Press Esc -> signals done=true.
	_, _, done := m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if !done {
		t.Fatal("expected Esc to return done=true")
	}
}

func TestPromptsNavigationInstallAllUninstallAndClipboardFallback(t *testing.T) {
	demo := NewDemoBackend("coma")
	fb := &failingPromptBackend{DemoBackend: demo, clipErr: errors.New("no clipboard")}
	m := NewPromptsModel(fb)

	// Embedded view omits header and footer.
	embedded := m.View(ThemeForMode("coma"), true)
	if strings.Contains(embedded, "AGENT PROMPTS") {
		t.Fatalf("expected embedded view to omit header, got:\n%s", embedded)
	}

	// Move down to 3rd item (antigravity, initially uninstalled) and install via DemoBackend directly.
	m2 := NewPromptsModel(demo)
	m2, _, _ = m2.Update(tea.KeyMsg{Type: tea.KeyDown})
	m2, _, _ = m2.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'j'}})
	if m2.cursor != 2 {
		t.Fatalf("expected cursor at 2, got %d", m2.cursor)
	}
	m2, _, _ = m2.Update(tea.KeyMsg{Type: tea.KeySpace})
	if !m2.items[2].Installed {
		t.Fatalf("expected antigravity to be installed")
	}

	// Uninstall selected item.
	m2, _, _ = m2.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'u'}})
	if m2.items[2].Installed {
		t.Fatalf("expected antigravity to be uninstalled")
	}

	// Install all prompts.
	m2, _, _ = m2.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'a'}})
	for _, it := range m2.items {
		if !it.Installed {
			t.Fatalf("expected all prompts installed after 'a', %s was not", it.Agent)
		}
	}

	// Move back up with 'k' and Up.
	m2, _, _ = m2.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'k'}})
	m2, _, _ = m2.Update(tea.KeyMsg{Type: tea.KeyUp})
	if m2.cursor != 0 {
		t.Fatalf("expected cursor back at 0, got %d", m2.cursor)
	}

	// Clipboard error falls back to inline snippet display.
	m, _, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'c'}})
	view := m.View(ThemeForMode("coma"), false)
	if !strings.Contains(view, "clipboard unavailable") || !strings.Contains(view, "<!-- coma:start -->") {
		t.Fatalf("expected inline fallback snippet when clipboard fails, got:\n%s", view)
	}
}
