package tui

import (
	"errors"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"clamshell/core/session"
)

// fakeBackend wraps the demo backend with switchable failures, delays and call records.
type fakeBackend struct {
	*DemoBackend
	mu         sync.Mutex
	enterErr   error
	thawErr    error
	autoErr    error
	statusWait chan struct{}
	wifiWait   chan struct{}
	enterWait  chan struct{} // Enter runs until this is closed, then returns enterErr
	statuses   int
	inspects   int
	thaws      int
	enters     []bool // the offline flag of each enter
}

func newFake(mode string) *fakeBackend {
	return &fakeBackend{DemoBackend: NewDemoBackend(mode)}
}

func (f *fakeBackend) Status() StatusSnapshot {
	f.mu.Lock()
	f.statuses++
	wait := f.statusWait
	f.mu.Unlock()
	if wait != nil {
		<-wait
	}
	return f.DemoBackend.Status()
}

func (f *fakeBackend) InspectVitals(dry bool) VitalsSnapshot {
	f.mu.Lock()
	f.inspects++
	f.mu.Unlock()
	return f.DemoBackend.InspectVitals(dry)
}

func (f *fakeBackend) Enter(offline bool) error {
	f.mu.Lock()
	f.enters = append(f.enters, offline)
	wait := f.enterWait
	f.mu.Unlock()
	if wait != nil {
		<-wait
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.enterErr != nil {
		return f.enterErr
	}
	return f.DemoBackend.Enter(offline)
}

func (f *fakeBackend) Thaw() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.thaws++
	if f.thawErr != nil {
		return f.thawErr
	}
	return f.DemoBackend.Thaw()
}

func (f *fakeBackend) ListWifiProfiles() []string {
	if f.wifiWait != nil {
		<-f.wifiWait
	}
	return f.DemoBackend.ListWifiProfiles()
}

func TestMain(m *testing.M) {
	// Timers fire only when a test sends their message itself.
	tick = func(time.Duration, func(time.Time) tea.Msg) tea.Cmd { return func() tea.Msg { return nil } }
	os.Exit(m.Run())
}

// run executes a command tree and returns its messages, giving up on calls that block.
func run(cmd tea.Cmd) []tea.Msg {
	if cmd == nil {
		return nil
	}
	ch := make(chan tea.Msg, 1)
	go func() { ch <- cmd() }()
	select {
	case msg := <-ch:
		if b, ok := msg.(tea.BatchMsg); ok {
			var out []tea.Msg
			for _, c := range b {
				out = append(out, run(c)...)
			}
			return out
		}
		if msg == nil {
			return nil
		}
		return []tea.Msg{msg}
	case <-time.After(300 * time.Millisecond):
		return nil
	}
}

// settle delivers a command's results, and whatever they lead to, until nothing is left.
func settle(m tea.Model, cmd tea.Cmd) tea.Model {
	for _, msg := range run(cmd) {
		if _, quit := msg.(tea.QuitMsg); quit {
			continue
		}
		var next tea.Cmd
		m, next = m.Update(msg)
		m = settle(m, next)
	}
	return m
}

// animate plays the running animation to its end, including anything it starts.
func animate(m tea.Model) tea.Model {
	for i := 0; i < 200 && m.(Model).animating; i++ {
		var cmd tea.Cmd
		m, cmd = m.Update(animTickMsg{})
		m = settle(m, cmd)
	}
	return m
}

func key(s string) tea.KeyMsg {
	switch s {
	case "enter":
		return tea.KeyMsg{Type: tea.KeyEnter}
	case "esc":
		return tea.KeyMsg{Type: tea.KeyEsc}
	case "ctrl+c":
		return tea.KeyMsg{Type: tea.KeyCtrlC}
	}
	return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s)}
}

func press(m tea.Model, s string) tea.Model {
	m, cmd := m.Update(key(s))
	return animate(settle(m, cmd))
}

func open(t *testing.T, b Backend, w, h int) tea.Model {
	t.Helper()
	m := NewModel(b, Options{})
	tm, cmd := m.Update(tea.WindowSizeMsg{Width: w, Height: h})
	tm = settle(tm, cmd)
	return settle(tm, m.Init())
}

func text(m tea.Model) string { return ansi.Strip(m.View()) }

func modeOf(m tea.Model) string { return m.(Model).status.Mode }

func TestCapitalOEntersOffline(t *testing.T) {
	f := newFake("normal")
	press(open(t, f, 100, 30), "O")
	if len(f.enters) != 1 || !f.enters[0] {
		t.Fatalf("Shift+O must enter offline, got %v", f.enters)
	}
}

func (f *fakeBackend) thawCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.thaws
}

// entering returns a model whose Enter runs in the background, and where its result will arrive.
func entering(t *testing.T, f *fakeBackend) (tea.Model, <-chan tea.Msg) {
	t.Helper()
	f.enterWait = make(chan struct{})
	m := open(t, f, 100, 30)
	m, _ = m.Update(key("e"))
	for i := 0; i < 200; i++ {
		var cmd tea.Cmd
		if m, cmd = m.Update(animTickMsg{}); !m.(Model).animating {
			return m, background(cmd)
		}
	}
	t.Fatal("the lid never closed")
	return nil, nil
}

func background(cmd tea.Cmd) <-chan tea.Msg {
	out := make(chan tea.Msg, 1)
	go func() { out <- cmd() }()
	return out
}

func receive(t *testing.T, ch <-chan tea.Msg) tea.Msg {
	t.Helper()
	select {
	case msg := <-ch:
		return msg
	case <-time.After(3 * time.Second):
		t.Fatal("no result")
		return nil
	}
}

func TestThawWhileEnteringRunsAtOnce(t *testing.T) {
	// The results can arrive in either order, and a late Enter may even have succeeded.
	for _, enterFirst := range []bool{true, false} {
		for _, enterErr := range []error{session.ErrAborted, nil} {
			f := newFake("normal")
			f.enterErr = enterErr
			m, enter := entering(t, f)
			m, cmd := m.Update(key("t"))
			if cmd == nil {
				t.Fatal("t must start a thaw")
			}
			thaw := background(cmd)
			for start := time.Now(); f.thawCount() == 0; time.Sleep(time.Millisecond) {
				if time.Since(start) > 2*time.Second {
					t.Fatal("the thaw waits for the running enter")
				}
			}
			wantText(t, m, "Cancelling")
			close(f.enterWait)
			first, second := receive(t, enter), receive(t, thaw)
			if !enterFirst {
				first, second = second, first
			}
			m, _ = m.Update(first)
			m, _ = m.Update(second)
			m = animate(m)
			if modeOf(m) != "normal" || m.(Model).op != opNone || m.(Model).errMsg != "" {
				t.Fatalf("first=%v err=%v: mode=%s op=%v error=%q", enterFirst, enterErr, modeOf(m), m.(Model).op, m.(Model).errMsg)
			}
		}
	}
}

// Another thaw, from the command line or from opening the lid, is no failure either.
func TestCancelledEnterIsNotAnError(t *testing.T) {
	f := newFake("normal")
	f.enterErr = errors.New(session.ErrAborted.Error()) // it crosses a process boundary as text
	m := press(open(t, f, 100, 30), "e")
	if modeOf(m) != "normal" || m.(Model).errMsg != "" {
		t.Fatalf("mode=%s error=%q", modeOf(m), m.(Model).errMsg)
	}
}

func TestFooterStandsClearOfTheBackground(t *testing.T) {
	for w := 20; w <= 140; w++ {
		lines := strings.Split(text(open(t, newFake("normal"), w, 24)), "\n")
		line := lines[len(lines)-2]
		if at := strings.Index(line, "q quit"); at < 0 || !strings.HasPrefix(line[at:], "q quit ") {
			t.Fatalf("width %d: %q", w, line)
		}
		for _, hint := range []string{"e enter now", "q quit"} {
			if at := strings.Index(line, hint); at >= 0 && (at == 0 || line[at-1] != ' ') {
				t.Fatalf("width %d: %q", w, line)
			}
		}
	}
}

func TestFailedThawOffersRetry(t *testing.T) {
	f := newFake("coma")
	f.thawErr = errors.New("open C:\\x\\state.json: Access is denied.")
	m := press(open(t, f, 80, 24), "t")
	out := text(m)
	if modeOf(m) != "coma" || !strings.Contains(out, "Still in Coma") || !strings.Contains(out, "try again") {
		t.Fatalf("no clear retry after a failed thaw:\n%s", out)
	}
	if strings.Contains(out, "state.json") {
		t.Fatalf("raw path leaked into the error:\n%s", out)
	}
	f.thawErr = nil
	if m = press(m, "t"); modeOf(m) != "normal" || strings.Contains(text(m), "Still in Coma") {
		t.Fatalf("retry did not clear the error:\n%s", text(m))
	}
}

// The poll read "coma" before the thaw and is delivered after it.
func TestStalePollCannotUndoThaw(t *testing.T) {
	f := newFake("coma")
	m := open(t, f, 100, 30)
	m, poll := m.Update(pollTickMsg{})
	stale := run(poll)
	if len(stale) == 0 {
		t.Fatal("expected a poll result")
	}
	m = press(m, "t")
	for _, msg := range stale {
		m, _ = m.Update(msg)
	}
	if modeOf(m) != "normal" {
		t.Fatalf("stale poll flipped the screen back to %s", modeOf(m))
	}
}

func TestPollsDoNotOverlap(t *testing.T) {
	f := newFake("normal")
	m := open(t, f, 100, 30)
	f.mu.Lock()
	f.statusWait = make(chan struct{})
	before := f.statuses
	f.mu.Unlock()
	for i := 0; i < 4; i++ {
		var cmd tea.Cmd
		m, cmd = m.Update(pollTickMsg{})
		run(cmd)
	}
	f.mu.Lock()
	got := f.statuses - before
	f.mu.Unlock()
	close(f.statusWait)
	if got != 1 {
		t.Fatalf("want one status call in flight, got %d", got)
	}
}

func TestSlowBackendDoesNotFreezeOpening(t *testing.T) {
	f := newFake("normal")
	f.statusWait = make(chan struct{})
	f.wifiWait = make(chan struct{})
	done := make(chan tea.Model, 1)
	go func() {
		var m tea.Model = NewModel(f, Options{})
		m, _ = m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
		m, _ = m.Update(key("s"))
		done <- m
	}()
	select {
	case m := <-done:
		if !strings.Contains(text(m), "1/3") {
			t.Fatalf("setup did not open:\n%s", text(m))
		}
	case <-time.After(2 * time.Second):
		t.Fatal("a slow backend froze the UI")
	}
	close(f.statusWait)
	close(f.wifiWait)
}

// An enter can fail halfway. Claiming "normal" would hide that the laptop still needs a thaw.
func TestFailedEnterShowsTheRealMode(t *testing.T) {
	f := newFake("normal")
	m := open(t, f, 100, 30)
	f.enterErr = errors.New("could not freeze everything")
	f.DemoBackend.Enter(false)
	if m = press(m, "e"); modeOf(m) != "coma" {
		t.Fatalf("backend is in coma, screen says %s", modeOf(m))
	}
}

func TestNoForcedSetupOnFirstRun(t *testing.T) {
	f := newFake("normal")
	f.cfg, f.hasCfg = SetupConfig{}, false
	if out := text(open(t, f, 100, 30)); strings.Contains(out, "SETUP") {
		t.Fatalf("setup must be optional:\n%s", out)
	}
}

func TestIdleComaStopsWorking(t *testing.T) {
	f := newFake("coma")
	m := open(t, f, 100, 30)
	ticking := true
	for i := 0; i < 100 && ticking; i++ {
		var cmd tea.Cmd
		m, cmd = m.Update(ambientTickMsg{})
		ticking = cmd != nil
	}
	if ticking {
		t.Fatal("ambient motion never stops")
	}
	before := f.inspects
	view := m.View()
	for i := 0; i < 5; i++ {
		var cmd tea.Cmd
		m, cmd = m.Update(pollTickMsg{})
		m = settle(m, cmd)
	}
	if f.inspects != before {
		t.Fatalf("idle Coma ran %d process scans", f.inspects-before)
	}
	if m.View() != view {
		t.Fatal("idle Coma keeps redrawing")
	}
	if m = press(m, "x"); !m.(Model).ambient || f.inspects == before {
		t.Fatal("a key must wake the screen up")
	}
}

func TestViewAlwaysFitsTheTerminal(t *testing.T) {
	long := errors.New(strings.Repeat("the power plan could not be changed because something held it ", 6))
	for _, size := range [][2]int{{20, 6}, {40, 12}, {59, 17}, {60, 18}, {80, 24}, {96, 18}, {100, 30}, {140, 40}, {300, 80}} {
		for _, mode := range []string{"normal", "coma", "deep-coma", "critical"} {
			for _, keys := range [][]string{{}, {"v"}, {"d"}, {"s"}, {"p"}, {"t"}, {"t", "v"}} {
				f := newFake(mode)
				f.thawErr = long
				m := open(t, f, size[0], size[1])
				check := func(at string) {
					t.Helper()
					lines := strings.Split(m.View(), "\n")
					if len(lines) != size[1] {
						t.Fatalf("%v %s %v %s: %d rows", size, mode, keys, at, len(lines))
					}
					for i, l := range lines {
						if w := lipgloss.Width(l); w != size[0] {
							t.Fatalf("%v %s %v %s: row %d is %d wide:\n%s", size, mode, keys, at, i, w, text(m))
						}
					}
				}
				check("start")
				for _, k := range keys {
					var cmd tea.Cmd
					m, cmd = m.Update(key(k))
					m = settle(m, cmd)
					for i := 0; i < 60 && m.(Model).animating; i++ {
						m, _ = m.Update(animTickMsg{})
						check("mid-animation")
					}
				}
				check("end")
				if size[0] >= 40 && m.(Model).screen == screenMain && !strings.Contains(text(m), "q quit") {
					t.Fatalf("%v %s %v: footer is gone:\n%s", size, mode, keys, text(m))
				}
			}
		}
	}
}

func TestWideCharacterSSIDStaysAligned(t *testing.T) {
	v := NewDemoBackend("coma").InspectVitals(false)
	v.Net.SSID = "コーヒーショップの無線LAN"
	v.Net.Networks = []VisibleNetworkInfo{{SSID: "コーヒーショップの無線LAN", SignalPct: 50}, {SSID: "evil\x1b[31m\nname", SignalPct: 50}, {SSID: "plain", SignalPct: 50}}
	theme := ThemeForMode("coma")
	out := ansi.Strip(strings.Join(BottomVitalsLines(v, theme, 43), "\n"))
	if strings.ContainsRune(out, '\uFFFD') || !strings.Contains(out, "コーヒ") {
		t.Fatalf("network name was cut mid-character: %q", out)
	}
	var cols []int
	for _, l := range strings.Split(ansi.Strip(renderVitalsBody(v, false, theme, 48)), "\n") {
		if i := strings.Index(l, " 50%"); i >= 0 {
			cols = append(cols, lipgloss.Width(l[:i]))
		}
	}
	if len(cols) != 3 || cols[0] != cols[1] || cols[1] != cols[2] {
		t.Fatalf("signal column is not aligned: %v", cols)
	}
}

func TestFailedInstallAllKeepsTheList(t *testing.T) {
	b := &emptyInstallBackend{DemoBackend: NewDemoBackend("normal")}
	m := press(press(open(t, b, 100, 40), "p"), "a")
	if out := text(m); !strings.Contains(out, "claude") || !strings.Contains(out, "failed") {
		t.Fatalf("list vanished after a failed install:\n%s", out)
	}
}

type emptyInstallBackend struct{ *DemoBackend }

func (emptyInstallBackend) InstallAllPrompts() ([]PromptItem, error) {
	return nil, errors.New("disk is full")
}
