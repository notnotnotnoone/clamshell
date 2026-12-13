package tui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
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

	closedView := ansi.Strip(tm.View())
	if !strings.Contains(closedView, "╭─────────╮") {
		t.Fatalf("expected clamshell art in minimal coma view, got:\n%s", closedView)
	}
	if !strings.Contains(closedView, "● wt.exe") || !strings.Contains(closedView, "● claude.exe") {
		t.Fatalf("expected blinking dots for working processes in minimal coma view, got:\n%s", closedView)
	}
	if !strings.Contains(closedView, "t thaw     v vitals     q") {
		t.Fatalf("expected whisper footer in closed view, got:\n%s", closedView)
	}
	if strings.Contains(closedView, "78%") || strings.Contains(closedView, "▄███▄") {
		t.Fatalf("expected wordmark and battery clutter dropped in minimal coma view, got:\n%s", closedView)
	}
	if strings.Contains(closedView, "demo:") {
		t.Fatalf("expected no demo: prefix in clamshell mode footer")
	}
	if strings.Contains(closedView, "PROTECTED WORKLOAD") {
		t.Fatalf("drawer should be hidden by default")
	}

	// Blink tick toggles working process dots between ● and ○.
	tm, _ = tm.Update(blinkTickMsg{})
	blinkOffView := ansi.Strip(tm.View())
	if !strings.Contains(blinkOffView, "○ wt.exe") {
		t.Fatalf("expected blinking dot to toggle to ○ on blinkTickMsg, got:\n%s", blinkOffView)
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
	if !strings.Contains(openView, "SYSTEM & POWER VITALS") {
		t.Fatalf("expected bottom vitals card visible after [v], got:\n%s", openView)
	}

	// Press 't' to thaw -> runs Thaw cmd first, then animates after un-coma completes.
	var thawCmd tea.Cmd
	tm, thawCmd = tm.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'t'}})
	if thawCmd == nil {
		t.Fatalf("expected 't' to return async thaw cmd")
	}
	if tm.(Model).rippleAnm.Active() {
		t.Fatalf("expected thaw animation NOT to start until un-coma completes")
	}
	tm, _ = tm.Update(thawCmd())
	if b.Status().Mode != "normal" {
		t.Fatalf("expected Thaw to flip mode to normal, got %q", b.Status().Mode)
	}
	if !tm.(Model).rippleAnm.Active() {
		t.Fatalf("expected thaw animation to start after un-coma completes")
	}
	// Normal view displays battery life remaining next to the bar.
	tm, _ = tm.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'v'}})
	for i := 0; i < 60; i++ {
		tm, _ = tm.Update(animTickMsg{})
	}
	normalView := tm.View()
	if !strings.Contains(normalView, "4h 18m") {
		t.Fatalf("expected battery life remaining in normal view, got:\n%s", normalView)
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

func TestModelAnimAndBreathGuardPreventsDuplicateChains(t *testing.T) {
	b := NewDemoBackend("normal")
	m := NewModel(b, Options{DemoMode: "normal"})
	tm, _ := m.Update(tea.WindowSizeMsg{Width: 120, Height: 35})

	// First 'v' starts an animation chain.
	var cmd tea.Cmd
	tm, cmd = tm.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'v'}})
	if cmd == nil {
		t.Fatalf("expected first 'v' to schedule anim tick")
	}
	model := tm.(Model)
	if !model.animating {
		t.Fatalf("expected animating=true after first 'v'")
	}

	// Second 'v' immediately must not start a duplicate anim chain.
	tm, cmd = tm.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'v'}})
	if cmd != nil {
		t.Fatalf("expected second 'v' while animating to return nil cmd, got non-nil")
	}

	// Step animation to completion; once settled, animTickMsg returns nil and clears animating.
	var lastCmd tea.Cmd
	for i := 0; i < 15; i++ {
		tm, lastCmd = tm.Update(animTickMsg{})
	}
	if lastCmd != nil {
		t.Fatalf("expected nil cmd once animation settled, got non-nil")
	}
	if tm.(Model).animating {
		t.Fatalf("expected animating=false once settled")
	}

	// Breath chain guard: NewModel in coma starts with breathing=true.
	bc := NewDemoBackend("coma")
	mc := NewModel(bc, Options{DemoMode: "coma"})
	if !mc.breathing {
		t.Fatalf("expected coma NewModel to initialize breathing=true")
	}
	// Thaw to normal, then breathTickMsg clears breathing and returns nil.
	tmc, thawCmd := mc.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'t'}})
	tmc, _ = tmc.Update(thawCmd())
	tmc, cmd = tmc.Update(breathTickMsg{})
	if cmd != nil {
		t.Fatalf("expected breathTickMsg in normal mode to return nil cmd")
	}
	// Press 'e' from normal triggers ripple + lid animation FIRST, then enters coma AFTER animation completes.
	bn := NewDemoBackend("normal")
	mn := NewModel(bn, Options{})
	tmn, _ := mn.Update(tea.WindowSizeMsg{Width: 120, Height: 35})
	tmn, cmd = tmn.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'e'}})
	if cmd == nil {
		t.Fatalf("expected 'e' to trigger ripple + lid animation")
	}
	if !tmn.(Model).rippleAnm.Active() {
		t.Fatalf("expected ripple animation active after pressing 'e'")
	}
	if bn.Status().Mode != "normal" {
		t.Fatalf("expected backend NOT to enter coma before animation completes, got %q", bn.Status().Mode)
	}
	// Step animation ticks until ripple + lid settle and enterComaCmd is emitted.
	var enterCmd tea.Cmd
	for i := 0; i < 60; i++ {
		var stepCmd tea.Cmd
		tmn, stepCmd = tmn.Update(animTickMsg{})
		if !tmn.(Model).pendingEnter && tmn.(Model).entering {
			enterCmd = stepCmd
			break
		}
	}
	if enterCmd == nil {
		t.Fatalf("expected enterComaCmd once close animation finished")
	}
	tmn, _ = tmn.Update(enterCmd())
	if bn.Status().Mode != "coma" {
		t.Fatalf("expected mode coma after enter animation + cmd, got %q", bn.Status().Mode)
	}
}

func TestModelFullscreenToggledOnEnterAndThaw(t *testing.T) {
	b := NewDemoBackend("normal")
	m := NewModel(b, Options{DemoMode: "normal"})
	var events []bool
	m.fullscreenFn = func(enter bool) bool {
		events = append(events, enter)
		return true
	}

	tm, _ := m.Update(tea.WindowSizeMsg{Width: 120, Height: 35})
	tm, _ = tm.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'e'}})
	if len(events) != 1 || !events[0] {
		t.Fatalf("expected fullscreen enter on 'e', got %v", events)
	}

	var enterCmd tea.Cmd
	for i := 0; i < 60; i++ {
		var stepCmd tea.Cmd
		tm, stepCmd = tm.Update(animTickMsg{})
		if !tm.(Model).pendingEnter && tm.(Model).entering {
			enterCmd = stepCmd
			break
		}
	}
	tm, _ = tm.Update(enterCmd())
	// Should not toggle fullscreen a second time when already fullscreened.
	if len(events) != 1 {
		t.Fatalf("expected no duplicate fullscreen enter call, got %v", events)
	}

	var thawCmd tea.Cmd
	tm, thawCmd = tm.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'t'}})
	tm, _ = tm.Update(thawCmd())
	if len(events) != 2 || events[1] {
		t.Fatalf("expected fullscreen exit on thaw, got %v", events)
	}
}
