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
	return PromptItem{FixPrompt: "Append coma managed block to /readonly/AGENTS.md"}, errors.New("permission denied")
}

func (f *failingPromptBackend) CopyToClipboard(text string) error {
	if f.clipErr != nil {
		return f.clipErr
	}
	return f.DemoBackend.CopyToClipboard(text)
}

func TestFailedInstallOffersFixPrompt(t *testing.T) {
	demo := NewDemoBackend("normal")
	m := press(press(open(t, &failingPromptBackend{DemoBackend: demo}, 100, 40), "p"), "enter")
	wantText(t, m, "✕ claude", "Copy fix prompt")
	m = press(m, "c")
	if !strings.Contains(demo.lastClip, "Append coma managed block") {
		t.Fatalf("copied %q", demo.lastClip)
	}
	wantText(t, press(m, "esc"), "turn on Auto")
}

func TestClipboardFailureShowsTheText(t *testing.T) {
	b := &failingPromptBackend{DemoBackend: NewDemoBackend("normal"), clipErr: errors.New("no clipboard")}
	m := press(press(open(t, b, 100, 40), "p"), "c")
	wantText(t, m, "clipboard unavailable", "<!-- coma:start -->")
}

func TestOutdatedPromptIsUpdatedWithEnter(t *testing.T) {
	demo := NewDemoBackend("normal")
	demo.prompts[0].Outdated = true
	m := press(open(t, demo, 60, 24), "p")
	wantText(t, m, "› ● claude       outdated, enter to update")
	m = press(m, "enter")
	wantText(t, m, "✓ updated claude", "› ● claude       ~/.claude/CLAUDE.md")
}

type someInstallBackend struct{ *DemoBackend }

func (b someInstallBackend) InstallAllPrompts() ([]PromptItem, error) {
	it, err := b.InstallPrompt("antigravity")
	return []PromptItem{it}, err
}

func TestInstallAllSaysWhatItSkipped(t *testing.T) {
	m := press(press(open(t, someInstallBackend{NewDemoBackend("normal")}, 100, 40), "p"), "a")
	wantText(t, m, "✓ installed 1, skipped 5 not used here", "● antigravity", "○ opencode")
}

func TestPromptsInstallAndUninstall(t *testing.T) {
	demo := NewDemoBackend("normal")
	m := press(open(t, demo, 100, 40), "p")
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyDown})
	m = press(press(m, "j"), " ")
	wantText(t, m, "› ● antigravity")
	m = press(m, "U")
	wantText(t, m, "› ○ antigravity")
	m = press(m, "a")
	for _, it := range demo.ListPrompts() {
		if !it.Installed {
			t.Fatalf("%s was not installed", it.Agent)
		}
	}
	m = press(press(m, "k"), "k")
	wantText(t, m, "› ● claude")
}
