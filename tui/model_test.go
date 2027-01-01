package tui

import (
	"errors"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

func (f *fakeBackend) SetAuto(on bool) error {
	if f.autoErr != nil {
		return f.autoErr
	}
	return f.DemoBackend.SetAuto(on)
}

func wantText(t *testing.T, m tea.Model, wants ...string) {
	t.Helper()
	for _, want := range wants {
		if !strings.Contains(text(m), want) {
			t.Fatalf("screen lacks %q:\n%s", want, text(m))
		}
	}
}

func quits(cmd tea.Cmd) bool {
	for _, msg := range run(cmd) {
		if _, ok := msg.(tea.QuitMsg); ok {
			return true
		}
	}
	return false
}

func TestAutoIsThePrimaryAction(t *testing.T) {
	for _, k := range []string{"a", "enter", "A"} {
		f := newFake("normal")
		m := open(t, f, 80, 24)
		wantText(t, m, "a · turn on Auto", "Agent running", "e enter now")
		m = press(m, k)
		wantText(t, m, "Auto is on. Just close the lid.", "It will keep working")
		if !f.AutoEnabled() || modeOf(m) != "normal" {
			t.Fatalf("%s: auto=%v mode=%s", k, f.AutoEnabled(), modeOf(m))
		}
		// A second Enter must not undo it or drop the laptop into Coma.
		if m = press(m, "enter"); !f.AutoEnabled() || len(f.enters) != 0 {
			t.Fatal("Enter must do nothing once Auto is on")
		}
		if press(m, "a"); f.AutoEnabled() {
			t.Fatal("a must turn Auto off again")
		}
	}
}

func TestComaShowsItsCPUCap(t *testing.T) {
	m := open(t, newFake("coma"), 80, 24)
	wantText(t, m, "CPU capped at 25%", "55 apps slowed")
	normal := open(t, newFake("normal"), 80, 24)
	if strings.Contains(text(normal), "CPU capped") {
		t.Fatalf("normal mode claims a CPU cap:\n%s", text(normal))
	}
}

func TestHotspotStatusTellsWhenItCanHotswap(t *testing.T) {
	for state, want := range map[string]string{
		"ok":      "Hotspot in range — ready to switch networks.",
		"weak":    "Your hotspot signal is weak.",
		"missing": "Your hotspot is not in range.",
	} {
		m := open(t, newFake("auto"), 80, 24).(Model)
		m.status.Hotspot = state
		wantText(t, m, want)
	}
}

func TestAutoScreenSaysWhatClosingTheLidDoes(t *testing.T) {
	f := newFake("auto")
	f.noAgent = true
	wantText(t, open(t, f, 80, 24), "No agent running. The laptop will sleep.")

	m := open(t, newFake("auto"), 80, 24)
	st := m.(Model).status
	st.Charging = true
	m, _ = m.Update(statusMsg{m.(Model).gen, st})
	wantText(t, m, "On battery, just close the lid", "Plugged in, the lid follows Windows settings.", "Press e to keep the agent working.")
}

func TestLowBatteryDoesNotPromiseComa(t *testing.T) {
	for _, mode := range []string{"normal", "auto"} {
		m := open(t, newFake(mode), 80, 24).(Model)
		m.status.Battery = m.status.BatteryCritical
		wantText(t, m, "Battery too low for Coma.", "The laptop will sleep.")
		if out := text(m); strings.Contains(out, "keep working") || strings.Contains(out, "ust close the lid") {
			t.Fatalf("%s promises Coma:\n%s", mode, out)
		}
		m.status.Battery++
		if strings.Contains(text(m), "too low") {
			t.Fatal("one percent above critical is enough")
		}
		m.status.Battery, m.status.Charging = 3, true
		if strings.Contains(text(m), "too low") {
			t.Fatal("the charge level does not matter while plugged in")
		}
	}
}

func TestSaysWhatMayBeClosed(t *testing.T) {
	const window = "You can close this window."
	wantText(t, open(t, newFake("auto"), 80, 24), window)
	if strings.Contains(text(open(t, newFake("normal"), 80, 24)), window) {
		t.Fatal("without Auto nothing happens once the window is closed")
	}
	for _, mode := range []string{"coma", "deep-coma"} {
		wantText(t, open(t, newFake(mode), 80, 24), "You can close the lid. Opening it wakes everything.")
	}
}

func TestGoodbyeOnlyWhileComaStaysOn(t *testing.T) {
	const want = "Coma is still on. Open the lid or run `coma thaw` to leave."
	coma := open(t, newFake("coma"), 80, 24).(Model)
	if got := coma.goodbye(); got != want {
		t.Fatalf("got %q", got)
	}
	coma.opts.DemoMode = "coma"
	normal := open(t, newFake("normal"), 80, 24)
	closing, _ := normal.Update(key("e")) // the backend was never asked
	for name, m := range map[string]tea.Model{"demo": coma, "normal": normal, "lid animation": closing} {
		if got := m.(Model).goodbye(); got != "" {
			t.Errorf("%s: %q", name, got)
		}
	}
}

func TestFailedAutoCanBeDismissed(t *testing.T) {
	f := newFake("normal")
	f.autoErr = errors.New("reg: SetLidAction: syscall 0x5: Access is denied.")
	m := press(open(t, f, 80, 24), "a")
	wantText(t, m, "Auto did not turn on. Windows denied access.", "a try again", "esc dismiss")
	if m = press(m, "esc"); strings.Contains(text(m), "did not turn on") {
		t.Fatal("esc must dismiss the error")
	}
}

func TestRetryAsksForTheSameAuto(t *testing.T) {
	// Auto counts as on, for example because only its last step failed.
	f := newFake("normal")
	m := open(t, f, 80, 24)
	f.autoErr = errors.New("the background helper did not start")
	f.DemoBackend.SetAuto(true)
	m = press(m, "a")
	wantText(t, m, "Auto did not turn on.", "a try again")
	f.autoErr = nil
	if m = press(m, "a"); !f.AutoEnabled() || m.(Model).errMsg != "" {
		t.Fatalf("the retry turned Auto off: %q", m.(Model).errMsg)
	}
	if press(m, "a"); f.AutoEnabled() {
		t.Fatal("after that, a toggles again")
	}

	f.autoErr = errors.New("nope")
	f.DemoBackend.SetAuto(true)
	m = press(press(open(t, f, 80, 24), "a"), "esc") // dismissed: a is no retry any more
	f.autoErr = nil
	if press(m, "a"); f.AutoEnabled() {
		t.Fatal("a must turn Auto off")
	}
}

func TestComaScreen(t *testing.T) {
	f := newFake("coma")
	m := open(t, f, 120, 35)
	wantText(t, m, "╭─────────╮", "● wt.exe", "Coma is on. Press t to thaw.", "t thaw     v vitals     q quit")
	if out := text(m); strings.Contains(out, "78%") || strings.Contains(out, "PROTECTED") {
		t.Fatalf("Coma screen must stay quiet:\n%s", out)
	}
	m, _ = m.Update(ambientTickMsg{})
	wantText(t, m, "○ wt.exe")

	if m = press(m, "enter"); f.thaws != 1 || modeOf(m) != "normal" {
		t.Fatalf("Enter must thaw: thaws=%d mode=%s", f.thaws, modeOf(m))
	}
	wantText(t, m, "4h 18m")
}

func TestEnterWaitsForTheLidToClose(t *testing.T) {
	f := newFake("normal")
	m := open(t, f, 100, 30)
	m, _ = m.Update(key("e"))
	if len(f.enters) != 0 || !m.(Model).animating {
		t.Fatal("the animation must play before the backend throttles the CPU")
	}
	if m = animate(m); len(f.enters) != 1 || modeOf(m) != "coma" {
		t.Fatalf("enter did not run: %v %s", f.enters, modeOf(m))
	}
}

func TestThawDuringLidAnimationCancels(t *testing.T) {
	f := newFake("normal")
	m := open(t, f, 100, 30)
	m, _ = m.Update(key("e"))
	m, _ = m.Update(animTickMsg{})
	if m = press(m, "t"); len(f.enters) != 0 || modeOf(m) != "normal" {
		t.Fatalf("t must cancel: enters=%v mode=%s", f.enters, modeOf(m))
	}
}

func TestNoHotspotEntersOfflineByItself(t *testing.T) {
	f := newFake("normal")
	f.cfg.HotspotName = ""
	press(open(t, f, 100, 30), "e")
	if len(f.enters) != 1 || !f.enters[0] {
		t.Fatalf("want an offline enter, got %v", f.enters)
	}
}

func TestQuitWaitsForARunningChange(t *testing.T) {
	f := newFake("normal")
	m := open(t, f, 100, 30)
	m, _ = m.Update(key("e"))
	m, enter := m.Update(key("q"))
	msgs := run(enter)
	if len(f.enters) != 1 || len(msgs) == 0 {
		t.Fatal("q right after e must still enter Coma")
	}
	wantText(t, m, "closing when this is done")
	if _, cmd := m.Update(msgs[0]); !quits(cmd) {
		t.Fatal("must close once Coma is on")
	}
	if _, cmd := m.Update(key("ctrl+c")); !quits(cmd) {
		t.Fatal("ctrl+c must always get out")
	}
}

func TestQuitStaysOpenToShowAFailure(t *testing.T) {
	f := newFake("coma")
	f.thawErr = errors.New("nope")
	m := open(t, f, 100, 30)
	m, thaw := m.Update(key("t"))
	m, _ = m.Update(key("q"))
	for _, msg := range run(thaw) {
		var cmd tea.Cmd
		if m, cmd = m.Update(msg); quits(cmd) {
			t.Fatal("closed without showing that the thaw failed")
		}
	}
	wantText(t, m, "Still in Coma. Nope.")
}

func TestAnimationStopsWhenSettled(t *testing.T) {
	m := open(t, newFake("normal"), 100, 30)
	m, _ = m.Update(key("v"))
	m, _ = m.Update(key("v")) // must join the running animation, not start a second one
	var cmd tea.Cmd
	for i := 0; i < 60; i++ {
		m, cmd = m.Update(animTickMsg{})
	}
	if cmd != nil || m.(Model).animating {
		t.Fatal("animation keeps ticking after it settled")
	}
}

// The battery dropping while the lid is shut must not start any animation.
func TestDeepComaWhileRestingStaysIdle(t *testing.T) {
	m := open(t, newFake("coma"), 100, 30)
	for i := 0; i <= ambientTicks; i++ {
		m, _ = m.Update(ambientTickMsg{})
	}
	st := m.(Model).status
	st.Mode = "deep-coma"
	m, _ = m.Update(statusMsg{m.(Model).gen, st})
	if m.(Model).animating || m.(Model).ambient {
		t.Fatal("a resting screen woke up")
	}
	wantText(t, m, "Deep Coma is on")
}

func TestDemoCyclesModes(t *testing.T) {
	var m tea.Model = NewModel(NewDemoBackend("normal"), Options{DemoMode: "normal"})
	for _, want := range []string{"coma", "deep-coma", "critical", "normal"} {
		if m = press(m, "g"); modeOf(m) != want {
			t.Fatalf("got %s want %s", modeOf(m), want)
		}
	}
}

func TestNoColor(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	m := open(t, newFake("normal"), 80, 24)
	if strings.Contains(m.View(), "\x1b") {
		t.Fatal("NO_COLOR must not emit colors")
	}
	wantText(t, m, "[ a · turn on Auto ]")
}

func TestPlainReason(t *testing.T) {
	for in, want := range map[string]string{
		`fork/exec C:\x\coma.exe: The system cannot find the file specified.`:      "The system cannot find the file specified.",
		`Post "https://discord.com/x": dial tcp: lookup discord.com: no such host`: "There is no internet connection.",
		"powercfg: battery is too low\n\tto start":                                 "Battery is too low to start.",
		"exit status 1": "",
		`the background helper does not respond, see C:\Users\Jo Doe\AppData\Local\Clamshell\host.log`: "The background helper does not respond.",
		`C:\Users\Jo\config.json has a mistake, using defaults`:                                        "Has a mistake, using defaults.",
		`copy to "C:\Program Files\coma.exe" failed: exit status 1`:                                    "Copy failed.",
		`open C:\x\my notes.md: The disk is full.`:                                                     "The disk is full.",
		`C:\Users\Jo\coma.exe`: "",
		"\x1b[31mred\x1b[0m":   "Red.",
	} {
		if got := plainReason(errors.New(in)); got != want {
			t.Errorf("%q: got %q want %q", in, got, want)
		}
	}
}

func TestTextIsReadableOnEveryRow(t *testing.T) {
	for _, mode := range []string{"normal", "coma", "deep-coma", "critical"} {
		theme := ThemeForMode(mode)
		for y := 0; y < 24; y++ {
			bg := theme.GradientAt(float64(y) / 23)
			for _, fg := range []RGB{parseHexRGB(string(theme.Text)), parseHexRGB(string(theme.Danger))} {
				if c := contrast(readable(fg, bg, 4.5), bg); c < 4.5 {
					t.Errorf("%s row %d: contrast %.1f", mode, y, c)
				}
			}
		}
	}
}
