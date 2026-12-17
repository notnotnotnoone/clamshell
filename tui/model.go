package tui

import (
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

type screenKind int

const (
	screenMain screenKind = iota
	screenWizard
	screenPrompts
)

type animTickMsg struct{}
type breathTickMsg struct{}
type blinkTickMsg struct{}
type pollTickMsg struct{}
type vitalsLoadedMsg struct {
	vitals VitalsSnapshot
	dryRun bool
}
type pollLoadedMsg struct {
	status StatusSnapshot
	vitals *VitalsSnapshot
	dryRun bool
}
type enterDoneMsg struct {
	err    error
	status StatusSnapshot
}
type thawDoneMsg struct {
	err    error
	status StatusSnapshot
}

const (
	animInterval   = 16 * time.Millisecond
	breathInterval = 1500 * time.Millisecond
	blinkInterval  = 700 * time.Millisecond
	pollInterval   = 5 * time.Second
)

type Model struct {
	backend   Backend
	opts      Options
	screen    screenKind
	status    StatusSnapshot
	vitals    VitalsSnapshot
	hasVitals bool
	dryRun    bool
	errMsg    string
	width     int
	height    int
	drawer    DrawerModel
	drawerAnm DrawerAnim
	lidAnm    LidAnim
	rippleAnm RippleAnim
	breathAnm BreathAnim
	animating      bool
	breathing      bool
	blinking       bool
	blinkOn        bool
	pendingEnter   bool
	pendingOffline bool
	entering       bool
	thawing        bool
	weFullscreened bool
	fullscreenFn   func(enter bool) bool
	wizard         WizardModel
	prompts        PromptsModel
}

func NewModel(b Backend, opts Options) Model {
	st := b.Status()
	m := Model{
		backend: b,
		opts:    opts,
		status:  st,
		width:   100,
		height:  30,
		blinkOn: true,
		drawer:  NewDrawer(),
		prompts: NewPromptsModel(b),
	}
	if st.Mode == "normal" {
		m.lidAnm.Snap(0)
	} else {
		m.lidAnm.Snap(3)
		m.breathing = true
		m.blinking = true
		if m.isDemoBackend() {
			m.vitals = b.InspectVitals(false)
			m.hasVitals = true
		}
	}
	if _, ok := b.LoadSetupConfig(); !ok && opts.DemoMode == "" {
		m.screen = screenWizard
		m.wizard = NewWizardModel(b)
	}
	return m
}

func (m Model) Init() tea.Cmd {
	cmds := []tea.Cmd{schedulePoll()}
	if m.breathing {
		cmds = append(cmds, scheduleBreath())
	}
	if m.blinking {
		cmds = append(cmds, scheduleBlink())
	}
	if !m.isDemoBackend() {
		cmds = append(cmds, fetchVitalsCmd(m.backend, false))
	}
	return tea.Batch(cmds...)
}

func (m Model) isDemoBackend() bool {
	_, ok := m.backend.(*DemoBackend)
	return ok
}

func fetchVitalsCmd(b Backend, dryRun bool) tea.Cmd {
	return func() tea.Msg {
		return vitalsLoadedMsg{vitals: b.InspectVitals(dryRun), dryRun: dryRun}
	}
}

func fetchPollCmd(b Backend, needVitals, dryRun bool) tea.Cmd {
	return func() tea.Msg {
		st := b.Status()
		var vp *VitalsSnapshot
		if needVitals {
			v := b.InspectVitals(dryRun)
			vp = &v
		}
		return pollLoadedMsg{status: st, vitals: vp, dryRun: dryRun}
	}
}

func enterComaCmd(b Backend, offline bool) tea.Cmd {
	return func() tea.Msg {
		err := b.Enter(offline)
		return enterDoneMsg{err: err, status: b.Status()}
	}
}

func thawComaCmd(b Backend) tea.Cmd {
	return func() tea.Msg {
		err := b.Thaw()
		return thawDoneMsg{err: err, status: b.Status()}
	}
}

func scheduleAnim() tea.Cmd {
	return tea.Tick(animInterval, func(time.Time) tea.Msg { return animTickMsg{} })
}

func scheduleBreath() tea.Cmd {
	return tea.Tick(breathInterval, func(time.Time) tea.Msg { return breathTickMsg{} })
}

func scheduleBlink() tea.Cmd {
	return tea.Tick(blinkInterval, func(time.Time) tea.Msg { return blinkTickMsg{} })
}

func schedulePoll() tea.Cmd {
	return tea.Tick(pollInterval, func(time.Time) tea.Msg { return pollTickMsg{} })
}

func (m *Model) startAnim() tea.Cmd {
	if m.animating {
		return nil
	}
	m.animating = true
	return scheduleAnim()
}

func (m *Model) startBreath() tea.Cmd {
	if m.breathing {
		return nil
	}
	m.breathing = true
	return scheduleBreath()
}

func (m *Model) startBlink() tea.Cmd {
	if m.blinking {
		return nil
	}
	m.blinking = true
	m.blinkOn = true
	return scheduleBlink()
}

func (m *Model) syncFullscreen(want bool) {
	if m.fullscreenFn == nil {
		return
	}
	if want {
		if !m.weFullscreened && m.fullscreenFn(true) {
			m.weFullscreened = true
		}
		return
	}
	if m.weFullscreened {
		m.fullscreenFn(false)
		m.weFullscreened = false
	}
}

func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		m.resizeDrawer()
		return m, nil

	case animTickMsg:
		dActive := m.drawerAnm.Step(animInterval)
		lActive := m.lidAnm.Step(animInterval)
		rActive := m.rippleAnm.Step(animInterval)
		var cmds []tea.Cmd
		if m.pendingEnter && !lActive && !rActive {
			m.pendingEnter = false
			m.entering = true
			cmds = append(cmds, enterComaCmd(m.backend, m.pendingOffline))
		}
		if dActive || lActive || rActive {
			cmds = append(cmds, scheduleAnim())
		} else {
			m.animating = false
		}
		if len(cmds) == 0 {
			return m, nil
		}
		if len(cmds) == 1 {
			return m, cmds[0]
		}
		return m, tea.Batch(cmds...)

	case enterDoneMsg:
		m.entering = false
		if msg.err != nil {
			prevTheme := ThemeForMode(m.status.Mode)
			m.errMsg = msg.err.Error()
			m.status = msg.status
			m.status.Mode = "normal"
			m.syncFullscreen(false)
			m.lidAnm.Open()
			m.rippleAnm.Trigger(prevTheme, ThemeForMode("normal"))
			return m, m.startAnim()
		}
		m.status = msg.status
		if m.status.Mode == "normal" {
			m.status.Mode = "coma"
		}
		m.syncFullscreen(true)
		var cmds []tea.Cmd
		if cmd := m.startBreath(); cmd != nil {
			cmds = append(cmds, cmd)
		}
		if cmd := m.startBlink(); cmd != nil {
			cmds = append(cmds, cmd)
		}
		if m.isDemoBackend() {
			m.vitals = m.backend.InspectVitals(false)
			m.hasVitals = true
		} else {
			cmds = append(cmds, fetchVitalsCmd(m.backend, false))
		}
		return m, tea.Batch(cmds...)

	case thawDoneMsg:
		m.thawing = false
		if msg.err != nil {
			m.errMsg = msg.err.Error()
			return m, nil
		}
		prevTheme := ThemeForMode(m.status.Mode)
		m.status = msg.status
		m.syncFullscreen(false)
		m.lidAnm.Open()
		m.rippleAnm.Trigger(prevTheme, ThemeForMode("normal"))
		var cmds []tea.Cmd
		if cmd := m.startAnim(); cmd != nil {
			cmds = append(cmds, cmd)
		}
		if m.drawerAnm.Open() && !m.isDemoBackend() {
			cmds = append(cmds, fetchVitalsCmd(m.backend, m.dryRun))
		}
		return m, tea.Batch(cmds...)

	case breathTickMsg:
		if m.status.Mode != "normal" {
			m.breathAnm.Step()
			return m, scheduleBreath()
		}
		m.breathing = false
		return m, nil

	case blinkTickMsg:
		if m.status.Mode != "normal" {
			m.blinkOn = !m.blinkOn
			return m, scheduleBlink()
		}
		m.blinking = false
		return m, nil

	case vitalsLoadedMsg:
		if msg.dryRun == m.dryRun || !m.drawerAnm.Open() {
			m.vitals = msg.vitals
			m.hasVitals = true
			m.drawer.SetVitals(m.vitals, msg.dryRun)
		}
		return m, nil

	case pollLoadedMsg:
		if m.pendingEnter || m.entering || m.thawing {
			return m, nil
		}
		prevMode := m.status.Mode
		m.status = msg.status
		if msg.vitals != nil && msg.dryRun == m.dryRun {
			m.vitals = *msg.vitals
			m.hasVitals = true
			m.drawer.SetVitals(m.vitals, msg.dryRun)
		}
		var cmds []tea.Cmd
		if prevMode == "normal" && m.status.Mode != "normal" {
			m.syncFullscreen(true)
			m.lidAnm.Close()
			m.rippleAnm.Trigger(ThemeForMode(prevMode), ThemeForMode(m.status.Mode))
			if cmd := m.startAnim(); cmd != nil {
				cmds = append(cmds, cmd)
			}
			if cmd := m.startBreath(); cmd != nil {
				cmds = append(cmds, cmd)
			}
			if cmd := m.startBlink(); cmd != nil {
				cmds = append(cmds, cmd)
			}
		} else if prevMode != "normal" && m.status.Mode == "normal" {
			m.syncFullscreen(false)
			m.lidAnm.Open()
			m.rippleAnm.Trigger(ThemeForMode(prevMode), ThemeForMode("normal"))
			if cmd := m.startAnim(); cmd != nil {
				cmds = append(cmds, cmd)
			}
		}
		return m, tea.Batch(cmds...)

	case pollTickMsg:
		if m.pendingEnter || m.entering || m.thawing {
			return m, schedulePoll()
		}
		if !m.isDemoBackend() {
			needVitals := m.drawerAnm.Open() || m.status.Mode != "normal"
			return m, tea.Batch(schedulePoll(), fetchPollCmd(m.backend, needVitals, m.dryRun))
		}
		prevMode := m.status.Mode
		m.status = m.backend.Status()
		if m.drawerAnm.Open() || m.status.Mode != "normal" {
			m.vitals = m.backend.InspectVitals(m.dryRun)
			m.hasVitals = true
			m.drawer.SetVitals(m.vitals, m.dryRun)
		}
		cmds := []tea.Cmd{schedulePoll()}
		if prevMode == "normal" && m.status.Mode != "normal" {
			m.syncFullscreen(true)
			m.lidAnm.Close()
			m.rippleAnm.Trigger(ThemeForMode(prevMode), ThemeForMode(m.status.Mode))
			if cmd := m.startAnim(); cmd != nil {
				cmds = append(cmds, cmd)
			}
			if cmd := m.startBreath(); cmd != nil {
				cmds = append(cmds, cmd)
			}
			if cmd := m.startBlink(); cmd != nil {
				cmds = append(cmds, cmd)
			}
		} else if prevMode != "normal" && m.status.Mode == "normal" {
			m.syncFullscreen(false)
			m.lidAnm.Open()
			m.rippleAnm.Trigger(ThemeForMode(prevMode), ThemeForMode("normal"))
			if cmd := m.startAnim(); cmd != nil {
				cmds = append(cmds, cmd)
			}
		}
		return m, tea.Batch(cmds...)
	}

	if k, ok := msg.(tea.KeyMsg); ok && k.String() == "ctrl+c" {
		m.syncFullscreen(false)
		return m, tea.Quit
	}

	switch m.screen {
	case screenWizard:
		var cmd tea.Cmd
		var done bool
		m.wizard, cmd, done = m.wizard.Update(msg)
		if done {
			m.screen = screenMain
			m.status = m.backend.Status()
		}
		return m, cmd

	case screenPrompts:
		var cmd tea.Cmd
		var done bool
		m.prompts, cmd, done = m.prompts.Update(msg)
		if done {
			m.screen = screenMain
		}
		return m, cmd
	}

	if k, ok := msg.(tea.KeyMsg); ok {
		// Lowercased so Shift or Caps Lock cannot disable a key, thaw above all.
		switch strings.ToLower(k.String()) {
		case "q":
			m.syncFullscreen(false)
			return m, tea.Quit
		case "v":
			m.errMsg = ""
			m.dryRun = false
			nextOpen := !m.drawerAnm.Open()
			m.drawerAnm.SetOpen(nextOpen)
			animCmd := m.startAnim()
			if nextOpen {
				m.resizeDrawer()
				if m.isDemoBackend() {
					m.vitals = m.backend.InspectVitals(false)
					m.hasVitals = true
					m.drawer.SetVitals(m.vitals, false)
					return m, animCmd
				}
				if !m.hasVitals {
					m.vitals = VitalsSnapshot{
						Insight: "Refreshing live telemetry…",
						Power:   PowerSnapshot{CPULoadPct: -1, HealthPct: -1, RAMUsedPct: -1},
					}
					m.drawer.SetVitals(m.vitals, false)
				}
				return m, tea.Batch(animCmd, fetchVitalsCmd(m.backend, false))
			}
			return m, animCmd
		case "d":
			if m.status.Mode == "normal" {
				m.errMsg = ""
				m.dryRun = true
				m.drawerAnm.SetOpen(true)
				m.resizeDrawer()
				animCmd := m.startAnim()
				if m.isDemoBackend() {
					m.vitals = m.backend.InspectVitals(true)
					m.hasVitals = true
					m.drawer.SetVitals(m.vitals, true)
					return m, animCmd
				}
				if !m.hasVitals {
					m.vitals = VitalsSnapshot{
						Insight: "Dry-run preview · loading telemetry…",
						Power:   PowerSnapshot{CPULoadPct: -1, HealthPct: -1, RAMUsedPct: -1},
					}
				} else {
					m.vitals.Insight = "Dry-run preview · 0 processes touched"
				}
				m.drawer.SetVitals(m.vitals, true)
				return m, tea.Batch(animCmd, fetchVitalsCmd(m.backend, true))
			}
		case "e", "o":
			if m.status.Mode == "normal" && !m.pendingEnter && !m.entering && !m.thawing {
				offline := k.String() == "o"
				m.errMsg = ""
				m.dryRun = false
				prevTheme := ThemeForMode(m.status.Mode)
				m.pendingEnter = true
				m.pendingOffline = offline
				m.status.Mode = "coma"
				m.syncFullscreen(true)
				m.lidAnm.Close()
				m.rippleAnm.Trigger(prevTheme, ThemeForMode("coma"))
				return m, tea.Batch(m.startAnim(), m.startBlink())
			}
		case "t":
			if m.status.Mode != "normal" && !m.pendingEnter && !m.entering && !m.thawing {
				m.errMsg = ""
				m.thawing = true
				return m, thawComaCmd(m.backend)
			}
		case "g":
			if m.opts.DemoMode != "" {
				modes := []string{"normal", "coma", "deep-coma", "critical"}
				next := "coma"
				for i, mode := range modes {
					if mode == m.status.Mode {
						next = modes[(i+1)%len(modes)]
						break
					}
				}
				prevTheme := ThemeForMode(m.status.Mode)
				if db, ok := m.backend.(*DemoBackend); ok {
					db.mode = next
				}
				m.status = m.backend.Status()
				m.status.Mode = next
				m.resizeDrawer()
				if m.drawerAnm.Open() || next != "normal" {
					m.vitals = m.backend.InspectVitals(m.dryRun)
					m.hasVitals = true
					m.drawer.SetVitals(m.vitals, m.dryRun)
				}
				if next == "normal" {
					m.syncFullscreen(false)
					m.lidAnm.Open()
				} else {
					m.syncFullscreen(true)
					m.lidAnm.Close()
				}
				m.rippleAnm.Trigger(prevTheme, ThemeForMode(next))
				cmdA := m.startAnim()
				if next != "normal" {
					cmdB := m.startBreath()
					cmdC := m.startBlink()
					return m, tea.Batch(cmdA, cmdB, cmdC)
				}
				return m, cmdA
			}
		case "p":
			m.errMsg = ""
			m.prompts = NewPromptsModel(m.backend)
			m.screen = screenPrompts
			return m, nil
		case "s":
			m.errMsg = ""
			m.wizard = NewWizardModel(m.backend)
			m.screen = screenWizard
			return m, nil
		}
	}

	if m.drawerAnm.Open() {
		var cmd tea.Cmd
		m.drawer, cmd = m.drawer.Update(msg)
		return m, cmd
	}
	return m, nil
}

func (m *Model) vitalsLeftCardWidth() int {
	w := 45
	switch m.status.Mode {
	case "normal":
		w = 51
	case "deep-coma":
		w = 47
	case "critical":
		w = 45
	}
	return w
}

func (m *Model) vitalsPaneMetrics() (leftInnerW, rightInnerW, paneH int) {
	heroLines := m.heroLines()
	heroInnerW, _, _ := heroBoxMetrics(heroLines, m.width)
	leftInnerW = 43
	if heroInnerW > leftInnerW {
		leftInnerW = heroInnerW
	}
	if m.width >= SplitRevealMinWidth {
		// Total outer box = 2 + leftInnerW + 3 + rightInnerW + 2 + 2 (borders) = leftInnerW + rightInnerW + 9
		availRight := m.width - leftInnerW - 13
		rightInnerW = 48
		if availRight < rightInnerW {
			rightInnerW = availRight
		}
		if rightInnerW < 30 {
			rightInnerW = 30
		}
		paneH = len(heroLines) + 1 + 7 + 4 // hero + gap + 7 bottom rows + extra rows so visible networks show
		if m.height < 31 {
			paneH = len(heroLines) + 1 + 7
		}
		if maxH := m.height - 7; maxH > 0 && paneH > maxH {
			paneH = maxH
		}
		if paneH < 14 {
			paneH = 14
		}
	} else {
		rightInnerW = m.width - 10
		if rightInnerW > 48 {
			rightInnerW = 48
		}
		if rightInnerW < 24 {
			rightInnerW = 24
		}
		paneH = 12
	}
	return leftInnerW, rightInnerW, paneH
}

func (m *Model) resizeDrawer() {
	_, rightInnerW, paneH := m.vitalsPaneMetrics()
	m.drawer.SetSize(rightInnerW+4, paneH+2)
}

func (m Model) View() string {
	theme := ThemeForMode(m.status.Mode)

	switch m.screen {
	case screenWizard:
		content := m.wizard.ViewCard(theme)
		footer := m.wizard.FooterText()
		if m.width < CompactMinWidth || m.height < 18 {
			block := lipgloss.JoinVertical(lipgloss.Center, content, "", theme.FooterStyle().Render(footer))
			return lipgloss.Place(m.width, m.height, lipgloss.Center, lipgloss.Center, block)
		}
		return RenderScene(theme, m.rippleAnm.State(), content, footer, m.width, m.height)

	case screenPrompts:
		content := m.prompts.ViewCard(theme, false)
		footer := m.prompts.FooterText()
		if m.width < CompactMinWidth || m.height < 18 {
			block := lipgloss.JoinVertical(lipgloss.Center, content, "", theme.FooterStyle().Render(footer))
			return lipgloss.Place(m.width, m.height, lipgloss.Center, lipgloss.Center, block)
		}
		return RenderScene(theme, m.rippleAnm.State(), content, footer, m.width, m.height)

	default:
		footer := m.mainFooter()
		if m.drawerAnm.Progress() <= 0.01 {
			if m.status.Mode != "normal" {
				return RenderComaMinimal(theme, m.rippleAnm.State(), m.lidAnm.Frame(), m.breathAnm.Phase(), m.vitals.Protected, m.hasVitals, m.blinkOn, m.errMsg, footer, m.width, m.height)
			}
			heroLines := m.heroLines()
			if m.width < CompactMinWidth || m.height < 18 {
				block := lipgloss.JoinVertical(lipgloss.Center, m.renderHeroCard(theme), "", theme.FooterStyle().Render(footer))
				return lipgloss.Place(m.width, m.height, lipgloss.Center, lipgloss.Center, block)
			}
			// Borderless floating hero directly on the full-screen 5-stop gradient (zero black box!).
			return RenderFloatingHero(theme, m.rippleAnm.State(), heroLines, footer, m.width, m.height)
		}
		heroLines := m.heroLines()
		if m.width < CompactMinWidth || m.height < 18 {
			leftW := m.vitalsLeftCardWidth()
			hero := m.renderHeroCardWithWidth(theme, leftW)
			bottomCard := RenderBottomVitalsCard(m.vitals, theme, leftW, true)
			dr := m.drawer.View(theme)
			content := ComposeVitalsDashboard(hero, bottomCard, dr, m.drawerAnm.Progress(), m.width, m.height, theme)
			block := lipgloss.JoinVertical(lipgloss.Center, content, "", theme.FooterStyle().Render(footer))
			return lipgloss.Place(m.width, m.height, lipgloss.Center, lipgloss.Center, block)
		}
		leftInnerW, rightInnerW, paneH := m.vitalsPaneMetrics()
		bottomLines := BottomVitalsLines(m.vitals, theme, leftInnerW)
		rightLines := m.drawer.BodyLines(theme, rightInnerW, paneH)
		return RenderFloatingVitals(theme, m.rippleAnm.State(), heroLines, bottomLines, rightLines, leftInnerW, rightInnerW, m.drawerAnm.Progress(), footer, m.width, m.height)
	}
}

func (m Model) heroPillLabel() string {
	if m.pendingEnter || m.entering {
		return "entering coma…"
	}
	if m.thawing {
		return "thawing…"
	}
	if m.status.Mode == "normal" {
		return "e · enter coma"
	}
	return "t · thaw"
}

func (m Model) heroBatteryLine() string {
	if m.status.Mode == "normal" {
		return BatteryBarWithLife(m.status.Battery, 10, m.status.BatteryLife)
	}
	return BatteryBar(m.status.Battery, 10)
}

func (m Model) heroLines() []HeroLine {
	sleeping := m.status.Mode != "normal"
	var lines []HeroLine
	for _, l := range strings.Split(ClamshellFrame(m.lidAnm.Frame(), m.breathAnm.Phase(), sleeping), "\n") {
		lines = append(lines, HeroLine{Text: l, Kind: "art"})
	}
	lines = append(lines, HeroLine{Kind: "blank"})
	for _, l := range strings.Split(Wordmark(m.status.Mode), "\n") {
		lines = append(lines, HeroLine{Text: l, Kind: "wordmark"})
	}
	lines = append(lines, HeroLine{Kind: "blank"})
	lines = append(lines, HeroLine{Text: m.heroBatteryLine(), Kind: "battery"})
	if m.status.Mode == "normal" && m.status.Hotspot == "missing" {
		lines = append(lines, HeroLine{Kind: "blank"})
		lines = append(lines, HeroLine{Text: "HOTSPOT NOT FOUND", Kind: "badge"})
	}
	lines = append(lines, HeroLine{Kind: "blank"})
	lines = append(lines, HeroLine{Text: m.heroPillLabel(), Kind: "pill"})
	if m.errMsg != "" {
		lines = append(lines, HeroLine{Kind: "blank"})
		lines = append(lines, HeroLine{Text: m.errMsg, Kind: "err"})
	}
	return lines
}

func (m Model) mainFooter() string {
	if m.drawerAnm.Open() {
		return "v hide     ↑/↓ scroll     p prompts     s setup     q"
	}
	if m.status.Mode == "normal" {
		return "v vitals     d dry-run     p prompts     s setup     q"
	}
	return "t thaw     v vitals     q"
}

func (m Model) renderHeroCard(theme Theme) string {
	cardW := 32
	switch m.status.Mode {
	case "normal":
		cardW = 51
	case "deep-coma":
		cardW = 47
	case "critical":
		cardW = 41
	}
	return m.renderHeroCardWithWidth(theme, cardW)
}

func (m Model) renderHeroCardWithWidth(theme Theme, cardW int) string {
	sleeping := m.status.Mode != "normal"
	artStyle := lipgloss.NewStyle().Foreground(theme.Accent).Background(theme.Surface)
	batStyle := lipgloss.NewStyle().Foreground(theme.Text).Background(theme.Surface)
	errStyle := lipgloss.NewStyle().Foreground(theme.Danger).Background(theme.Surface)

	var b strings.Builder
	b.WriteString(artStyle.Render(ClamshellFrame(m.lidAnm.Frame(), m.breathAnm.Phase(), sleeping)) + "\n\n")
	b.WriteString(RenderGradientText(Wordmark(m.status.Mode), theme) + "\n\n")
	b.WriteString(batStyle.Render(m.heroBatteryLine()) + "\n")

	if m.status.Mode == "normal" && m.status.Hotspot == "missing" {
		b.WriteString("\n" + theme.BadgeStyle().Render("HOTSPOT NOT FOUND") + "\n")
	}

	b.WriteString("\n")
	b.WriteString(theme.PillStyle(true).Render(m.heroPillLabel()))

	if m.errMsg != "" {
		b.WriteString("\n\n" + errStyle.Render(m.errMsg))
	}

	return theme.CardStyle(cardW).Render(b.String())
}

func Run(b Backend, opts Options) error {
	m := NewModel(b, opts)
	m.fullscreenFn = setTerminalFullscreen
	if m.status.Mode != "normal" {
		m.syncFullscreen(true)
	}
	p := tea.NewProgram(m, tea.WithAltScreen())
	finalModel, err := p.Run()
	if fm, ok := finalModel.(Model); ok && fm.weFullscreened {
		setTerminalFullscreen(false)
	}
	return err
}
