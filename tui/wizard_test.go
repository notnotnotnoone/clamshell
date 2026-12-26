package tui

import (
	"errors"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

func typeText(m tea.Model, s string) tea.Model {
	for _, r := range s {
		m = press(m, string(r))
	}
	return m
}

func TestWizardSavesConfig(t *testing.T) {
	f := newFake("normal")
	f.cfg = SetupConfig{}
	m := press(open(t, f, 100, 40), "s")
	wantText(t, m, "1/3", "OPTIONAL", "Campus-WiFi")
	m = press(typeText(m, "MyPhone_HS"), "enter")
	wantText(t, m, "2/3")
	m = typeText(m, "https://discord.com/api/webhooks/1/tok")
	m, buzz := m.Update(tea.KeyMsg{Type: tea.KeyCtrlB})
	wantText(t, m, "Sending…")
	m = settle(m, buzz)
	wantText(t, m, "buzz sent")
	m = press(m, "enter")
	wantText(t, m, "3/3", "claude")
	m = press(m, "S")
	wantText(t, m, "turn on Auto")
	if cfg, _ := f.LoadSetupConfig(); cfg.HotspotName != "MyPhone_HS" || !strings.HasSuffix(cfg.DiscordWebhook, "/tok") {
		t.Fatalf("saved %+v", cfg)
	}
}

func TestWizardStepsCanAllBeSkipped(t *testing.T) {
	f := newFake("normal")
	f.cfg = SetupConfig{}
	m := open(t, f, 100, 40)
	for _, k := range []string{"s", "enter", "enter", "s"} {
		m = press(m, k)
	}
	wantText(t, m, "turn on Auto")
	if f.Status().Hotspot != "off" {
		t.Fatal("an empty hotspot is valid and means off")
	}
}

func TestWizardNavigation(t *testing.T) {
	f := newFake("normal")
	m := press(open(t, f, 100, 40), "s")
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyDown})
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyDown})
	wantText(t, m, "› Campus-WiFi")
	m = press(press(press(m, "enter"), "enter"), "esc")
	wantText(t, m, "2/3")
	m = press(m, "esc")
	wantText(t, m, "1/3")
	m = press(m, "esc")
	wantText(t, m, "turn on Auto")
	if cfg, _ := f.LoadSetupConfig(); cfg.HotspotName != "Pixel_HS" {
		t.Fatalf("esc must not save, got %+v", cfg)
	}
}

type brokenBuzz struct{ *DemoBackend }

func (brokenBuzz) TestDiscordBuzz(hook string) error { return errors.New("rejected " + hook) }

func TestWizardHidesTheWebhookInErrors(t *testing.T) {
	m := press(press(open(t, brokenBuzz{NewDemoBackend("normal")}, 100, 40), "s"), "enter")
	m, cmd := m.Update(tea.KeyMsg{Type: tea.KeyCtrlB})
	m = settle(m, cmd)
	wantText(t, m, "Not sent")
	if strings.Contains(text(m), "secret") {
		t.Fatalf("webhook secret shown:\n%s", text(m))
	}
}
