package tui

import (
	"fmt"
	"os"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"clamshell/core/session"
)

type screenKind int

const (
	screenMain screenKind = iota
	screenWizard
	screenPrompts
)

// op is a change the backend is making. Only one runs at a time.
type op int

const (
	opNone op = iota
	opEnter
	opThaw
	opAuto
)

type animTickMsg struct{}
type ambientTickMsg struct{}
type pollTickMsg struct{}

// wantVitalsMsg asks for vitals from Init, which cannot change the model itself.
type wantVitalsMsg struct{}

// statusMsg and vitalsMsg carry the generation they were requested in, so that a slow
// read from before a change cannot overwrite what came after it.
type statusMsg struct {
	gen    int
	status StatusSnapshot
}
type vitalsMsg struct {
	gen    int
	dryRun bool
	vitals VitalsSnapshot
}
type opDoneMsg struct {
	gen    int
	op     op
	err    error
	status StatusSnapshot
}

const (
	framesPerSecond = 30
	animInterval    = time.Second / framesPerSecond
	ambientInterval = 1500 * time.Millisecond
	ambientTicks    = 20 // breathe for half a minute, then hold still to save battery
	pollInterval    = 5 * time.Second
	firstStatusWait = 250 * time.Millisecond
)

type Model struct {
	backend Backend
	opts    Options
	noColor bool
	width   int
	height  int
	screen  screenKind
	wizard  WizardModel
	prompts PromptsModel

	first   <-chan StatusSnapshot // the read NewModel started
	loading bool                  // no status yet
	status  StatusSnapshot
	gen     int
	polling bool // a status read is in flight

	vitals     VitalsSnapshot
	hasVitals  bool
	vitalsBusy bool
	dryRun     bool
	drawer     DrawerModel

	op           op
	pendingEnter bool // the lid is still closing on screen, the backend has not been asked yet
	offline      bool
	autoWant     bool
	entered      <-chan error // result of the running Enter
	cancelling   bool         // the running thaw stops an Enter
	thawQueued   bool
	quitting     bool
	errMsg       string
	errRetry     string
	errOp        op // what errMsg is about

	drawerAnm DrawerAnim
	lidAnm    LidAnim
	rippleAnm RippleAnim
	breathAnm BreathAnim
	animating bool
	ambient   bool
	restIn    int
	blinkOn   bool
}

func inComa(mode string) bool {
	return mode == "coma" || mode == "deep-coma" || mode == "critical"
}

func NewModel(b Backend, opts Options) Model {
	first := make(chan StatusSnapshot, 1)
	go func() { first <- b.Status() }()
	m := Model{
		backend: b,
		opts:    opts,
		noColor: os.Getenv("NO_COLOR") != "",
		first:   first,
		loading: true,
		polling: true,
		status:  StatusSnapshot{Mode: "normal", Battery: -1},
		blinkOn: true,
		drawer:  NewDrawer(),
	}
	// A short wait avoids flashing the normal screen when the laptop is in Coma.
	select {
	case st := <-first:
		m.polling = false
		m.setStatus(st)
	case <-time.After(firstStatusWait):
	}
	return m
}

func (m Model) Init() tea.Cmd {
	cmds := []tea.Cmd{schedulePoll()}
	if m.loading {
		first, gen := m.first, m.gen
		cmds = append(cmds, func() tea.Msg { return statusMsg{gen, <-first} })
	}
	if m.ambient {
		cmds = append(cmds, scheduleAmbient(), func() tea.Msg { return wantVitalsMsg{} })
	}
	return tea.Batch(cmds...)
}

var tick = tea.Tick // replaced in tests

func scheduleAnim() tea.Cmd {
	return tick(animInterval, func(time.Time) tea.Msg { return animTickMsg{} })
}

func scheduleAmbient() tea.Cmd {
	return tick(ambientInterval, func(time.Time) tea.Msg { return ambientTickMsg{} })
}

func schedulePoll() tea.Cmd {
	return tick(pollInterval, func(time.Time) tea.Msg { return pollTickMsg{} })
}

func (m *Model) startAnim() tea.Cmd {
	if m.animating {
		return nil
	}
	m.animating = true
	return scheduleAnim()
}

// wake restarts the breathing in Coma. It stops by itself after ambientTicks.
func (m *Model) wake() tea.Cmd {
	if !inComa(m.status.Mode) {
		return nil
	}
	m.restIn = ambientTicks
	if m.ambient {
		return nil
	}
	m.ambient = true
	return scheduleAmbient()
}

func (m *Model) resting() bool { return inComa(m.status.Mode) && !m.ambient }

func (m *Model) busy() bool { return m.op != opNone || m.pendingEnter }

func (m *Model) poll() tea.Cmd {
	if m.polling || m.busy() {
		return nil
	}
	m.polling = true
	b, gen := m.backend, m.gen
	return func() tea.Msg { return statusMsg{gen, b.Status()} }
}

// refreshVitals reads processes and networks, which is costly, so only while someone may be looking.
func (m *Model) refreshVitals() tea.Cmd {
	wanted := (m.drawerAnm.Open() || inComa(m.status.Mode)) && !m.resting()
	if m.vitalsBusy || m.busy() || !wanted {
		return nil
	}
	m.vitalsBusy = true
	b, gen, dry := m.backend, m.gen, m.dryRun
	return func() tea.Msg { return vitalsMsg{gen, dry, b.InspectVitals(dry)} }
}

// setStatus shows a new status and animates a change of mode.
func (m *Model) setStatus(st StatusSnapshot) tea.Cmd {
	if st.Mode == "" {
		st.Mode = "normal"
	}
	prev, first, resting := m.status.Mode, m.loading, m.resting()
	m.status, m.loading = st, false
	if first {
		if inComa(st.Mode) {
			m.lidAnm.Snap(3)
		}
		return m.wake()
	}
	if prev == st.Mode {
		return nil
	}
	m.gen++ // vitals read in the old mode no longer apply

	if inComa(st.Mode) {
		if m.dryRun {
			m.dryRun, m.hasVitals = false, false
		}
		if inComa(prev) && resting {
			return nil // the lid is probably shut: change color once and stay idle
		}
		m.lidAnm.Close()
	} else {
		m.lidAnm.Open()
	}
	if !m.noColor {
		m.rippleAnm.Trigger(ThemeForMode(prev), ThemeForMode(st.Mode))
	}
	return tea.Batch(m.startAnim(), m.wake())
}

func (m *Model) setMode(mode string) tea.Cmd {
	st := m.status
	st.Mode = mode
	return m.setStatus(st)
}

func (m *Model) start(o op, act func(Backend) error) tea.Cmd {
	m.op = o
	m.gen++
	m.errMsg = ""
	m.cancelling = false
	b, gen := m.backend, m.gen
	return func() tea.Msg {
		err := act(b)
		return opDoneMsg{gen, o, err, b.Status()}
	}
}

func (m *Model) startEnter() tea.Cmd {
	m.pendingEnter = false
	offline := m.offline
	entered := make(chan error, 1)
	m.entered = entered
	return m.start(opEnter, func(b Backend) error {
		err := b.Enter(offline)
		entered <- err
		return err
	})
}

// cancelEnter thaws while Enter still runs. The result of that Enter is then ignored, and the
// screen settles once both are done.
func (m *Model) cancelEnter() tea.Cmd {
	entered := m.entered
	cmd := m.start(opThaw, func(b Backend) error {
		err := b.Thaw()
		if <-entered == nil {
			err = b.Thaw() // it got through after all
		}
		return err
	})
	m.cancelling = true
	return cmd
}

func (m *Model) startThaw() tea.Cmd {
	m.thawQueued = false
	return m.start(opThaw, Backend.Thaw)
}

func (m *Model) startAuto(on bool) tea.Cmd {
	m.autoWant = on
	return m.start(opAuto, func(b Backend) error { return b.SetAuto(on) })
}

func (m *Model) fail(o op, what string, err error, retry string) {
	m.errMsg = strings.TrimSpace(what + " " + plainReason(err))
	m.errRetry = retry
	m.errOp = o
}

// cancelled recognises a thaw from elsewhere. The error may come from the helper as plain text.
func cancelled(err error) bool {
	return err != nil && strings.Contains(err.Error(), session.ErrAborted.Error())
}

// finish trusts the mode the backend reports over whether the call returned an error.
func (m *Model) finish(msg opDoneMsg) tea.Cmd {
	if msg.gen != m.gen {
		return nil // an Enter that was cancelled
	}
	m.op = opNone
	moved := m.setStatus(msg.status)
	if m.thawQueued {
		return tea.Batch(moved, m.startThaw())
	}

	coma := inComa(m.status.Mode)
	switch msg.op {
	case opEnter:
		if !coma && !cancelled(msg.err) {
			m.fail(msg.op, "Coma did not start.", msg.err, "e try again")
		} else if coma && msg.err != nil {
			m.fail(msg.op, "Coma is on, but something went wrong.", msg.err, "t thaw")
		}
	case opThaw:
		if coma {
			m.fail(msg.op, "Still in Coma.", msg.err, "t try again")
		} else if msg.err != nil {
			m.fail(msg.op, "Awake, but the cleanup did not finish.", msg.err, "t try again")
		}
	case opAuto:
		if msg.err != nil || m.status.Auto != m.autoWant {
			what := "Auto did not turn on."
			if !m.autoWant {
				what = "Auto did not turn off."
			}
			m.fail(msg.op, what, msg.err, "a try again")
		}
	}

	if m.quitting && m.errMsg == "" {
		return tea.Quit
	}
	m.quitting = false // stay open so the failure is seen
	return tea.Batch(moved, m.refreshVitals())
}

func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	cmd := m.update(msg)
	return m, cmd
}

func (m *Model) update(msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		return nil

	case animTickMsg:
		drawer := m.drawerAnm.Step(animInterval)
		lid := m.lidAnm.Step(animInterval)
		ripple := m.rippleAnm.Step(animInterval)
		if drawer || lid || ripple {
			return scheduleAnim()
		}
		m.animating = false
		if m.pendingEnter {
			return m.startEnter()
		}
		return nil

	case ambientTickMsg:
		if !inComa(m.status.Mode) || m.restIn <= 0 {
			m.ambient, m.blinkOn = false, true
			return nil
		}
		m.restIn--
		m.breathAnm.Step()
		m.blinkOn = !m.blinkOn
		return scheduleAmbient()

	case pollTickMsg:
		return tea.Batch(schedulePoll(), m.poll(), m.refreshVitals())

	case wantVitalsMsg:
		return m.refreshVitals()

	case statusMsg:
		m.polling = false
		if msg.gen != m.gen {
			return m.poll()
		}
		return tea.Batch(m.setStatus(msg.status), m.refreshVitals())

	case vitalsMsg:
		m.vitalsBusy = false
		if msg.gen != m.gen || msg.dryRun != m.dryRun {
			return m.refreshVitals()
		}
		m.vitals, m.hasVitals = msg.vitals, true
		return nil

	case opDoneMsg:
		return m.finish(msg)

	case tea.KeyMsg:
		if m.resting() {
			return tea.Batch(m.wake(), m.poll(), m.refreshVitals(), m.handleKey(msg))
		}
		return tea.Batch(m.wake(), m.handleKey(msg))
	}
	return m.updateScreen(msg)
}

// updateScreen passes a message to the open setup or prompts screen.
func (m *Model) updateScreen(msg tea.Msg) tea.Cmd {
	var cmd tea.Cmd
	var done bool
	switch m.screen {
	case screenWizard:
		m.wizard, cmd, done = m.wizard.Update(msg)
	case screenPrompts:
		m.prompts, cmd, done = m.prompts.Update(msg)
	}
	if done {
		m.screen = screenMain
		return tea.Batch(cmd, m.poll())
	}
	return cmd
}

func (m *Model) handleKey(msg tea.KeyMsg) tea.Cmd {
	// Lowercased so Shift or Caps Lock cannot disable a key, thaw above all.
	k := strings.ToLower(msg.String())
	if k == "ctrl+c" {
		if m.op == opNone || m.quitting {
			return tea.Quit
		}
		m.quitting = true
		return nil
	}
	if m.screen != screenMain {
		return m.updateScreen(msg)
	}

	coma := inComa(m.status.Mode)
	if k == "enter" && !m.loading {
		if coma {
			k = "t"
		} else if !m.status.Auto {
			k = "a"
		}
	}

	switch k {
	case "q":
		if m.pendingEnter {
			m.quitting = true // they asked for Coma and to close the app: do both
			return m.startEnter()
		}
		if m.op != opNone {
			m.quitting = true
			return nil
		}
		return tea.Quit

	case "esc":
		if m.errMsg != "" {
			m.errMsg = ""
			return nil
		}
		return m.setDrawer(false, m.dryRun)

	case "t":
		if m.pendingEnter {
			m.pendingEnter = false
			return tea.Batch(m.setMode("normal"), m.poll())
		}
		switch m.op {
		case opEnter:
			return m.cancelEnter()
		case opAuto:
			m.thawQueued = true
			return nil
		case opThaw:
			return nil
		}
		// Also allowed in normal mode: thawing twice is harmless and repairs leftovers.
		return m.startThaw()

	case "e", "o":
		if coma || m.loading || m.busy() {
			return nil
		}
		m.errMsg = ""
		m.offline = k == "o" || m.status.Hotspot == "off"
		m.pendingEnter = true
		return m.setMode("coma")

	case "a":
		if coma || m.loading || m.busy() {
			return nil
		}
		if m.errMsg != "" && m.errOp == opAuto {
			return m.startAuto(m.autoWant) // try the same again
		}
		return m.startAuto(!m.status.Auto)

	case "v":
		return m.setDrawer(!m.drawerAnm.Open() || m.dryRun, false)

	case "d":
		if coma {
			return nil
		}
		return m.setDrawer(!m.drawerAnm.Open() || !m.dryRun, true)

	case "p":
		m.prompts, m.screen = NewPromptsModel(m.backend), screenPrompts
		return m.prompts.Init()

	case "s":
		m.wizard, m.screen = NewWizardModel(m.backend), screenWizard
		return m.wizard.Init()

	case "g":
		if db, ok := m.backend.(*DemoBackend); ok && m.opts.DemoMode != "" && !m.busy() {
			next, ok := map[string]string{"normal": "coma", "coma": "deep-coma", "deep-coma": "critical"}[m.status.Mode]
			if !ok {
				next = "normal"
			}
			db.setMode(next)
			return tea.Batch(m.setStatus(db.Status()), m.refreshVitals())
		}
		return nil
	}

	if m.drawerAnm.Open() {
		m.syncDrawer(m.theme())
		var cmd tea.Cmd
		m.drawer, cmd = m.drawer.Update(msg)
		return cmd
	}
	return nil
}

// setDrawer opens or closes the drawer. Live and dry-run vitals never share the screen.
func (m *Model) setDrawer(open, dryRun bool) tea.Cmd {
	if open && dryRun != m.dryRun {
		m.dryRun, m.hasVitals = dryRun, false
	}
	if m.drawerAnm.Open() == open {
		return m.refreshVitals()
	}
	m.drawerAnm.SetOpen(open)
	return tea.Batch(m.startAnim(), m.refreshVitals())
}

// goodbye is what to know after the app closed, or "" when there is nothing.
func (m Model) goodbye() string {
	if m.opts.DemoMode != "" || m.pendingEnter || !inComa(m.status.Mode) {
		return ""
	}
	return "Coma is still on. Open the lid or run `coma thaw` to leave."
}

func Run(b Backend, opts Options) error {
	last, err := tea.NewProgram(NewModel(b, opts), tea.WithAltScreen(), tea.WithFPS(framesPerSecond)).Run()
	if m, ok := last.(Model); ok && m.goodbye() != "" {
		fmt.Println(m.goodbye())
	}
	return err
}
