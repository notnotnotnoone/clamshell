package tui

import (
	"fmt"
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
type pollTickMsg struct{}

const (
	animInterval   = 33 * time.Millisecond
	breathInterval = 1500 * time.Millisecond
	pollInterval   = 5 * time.Second
)

type Model struct {
	backend   Backend
	opts      Options
	screen    screenKind
	status    StatusSnapshot
	vitals    VitalsSnapshot
	dryRun    bool
	errMsg    string
	width     int
	height    int
	drawer    DrawerModel
	drawerAnm DrawerAnim
	lidAnm    LidAnim
	breathAnm BreathAnim
	animating bool
	breathing bool
	wizard    WizardModel
	prompts   PromptsModel
}

func NewModel(b Backend, opts Options) Model {
	st := b.Status()
	m := Model{
		backend: b,
		opts:    opts,
		status:  st,
		width:   100,
		height:  30,
		drawer:  NewDrawer(),
		prompts: NewPromptsModel(b),
	}
	if st.Mode == "normal" {
		m.lidAnm.Snap(0)
	} else {
		m.lidAnm.Snap(3)
		m.breathing = true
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
	return tea.Batch(cmds...)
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

func scheduleAnim() tea.Cmd {
	return tea.Tick(animInterval, func(time.Time) tea.Msg { return animTickMsg{} })
}

func scheduleBreath() tea.Cmd {
	return tea.Tick(breathInterval, func(time.Time) tea.Msg { return breathTickMsg{} })
}

func schedulePoll() tea.Cmd {
	return tea.Tick(pollInterval, func(time.Time) tea.Msg { return pollTickMsg{} })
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
		if dActive || lActive {
			return m, scheduleAnim()
		}
		m.animating = false
		return m, nil

	case breathTickMsg:
		if m.status.Mode != "normal" {
			m.breathAnm.Step()
			return m, scheduleBreath()
		}
		m.breathing = false
		return m, nil

	case pollTickMsg:
		prevMode := m.status.Mode
		m.status = m.backend.Status()
		if m.drawerAnm.Open() {
			m.vitals = m.backend.InspectVitals(m.dryRun)
			m.drawer.SetVitals(m.vitals, m.dryRun)
		}
		cmds := []tea.Cmd{schedulePoll()}
		if prevMode == "normal" && m.status.Mode != "normal" {
			m.lidAnm.Close()
			cmds = append(cmds, m.startAnim(), m.startBreath())
		} else if prevMode != "normal" && m.status.Mode == "normal" {
			m.lidAnm.Open()
			cmds = append(cmds, m.startAnim())
		}
		return m, tea.Batch(cmds...)
	}

	if k, ok := msg.(tea.KeyMsg); ok && k.String() == "ctrl+c" {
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

	// Main screen key handling.
	if k, ok := msg.(tea.KeyMsg); ok {
		switch k.String() {
		case "q":
			return m, tea.Quit
		case "v":
			m.dryRun = false
			nextOpen := !m.drawerAnm.Open()
			m.drawerAnm.SetOpen(nextOpen)
			if nextOpen {
				m.vitals = m.backend.InspectVitals(false)
				m.drawer.SetVitals(m.vitals, false)
			}
			return m, m.startAnim()
		case "d":
			if m.status.Mode == "normal" {
				m.dryRun = true
				m.vitals = m.backend.InspectVitals(true)
				m.drawer.SetVitals(m.vitals, true)
				m.drawerAnm.SetOpen(true)
				return m, m.startAnim()
			}
		case "e":
			if m.status.Mode == "normal" {
				m.errMsg = ""
				if err := m.backend.Enter(false); err != nil {
					m.errMsg = err.Error()
					return m, nil
				}
				m.dryRun = false
				m.status = m.backend.Status()
				m.lidAnm.Close()
				return m, tea.Batch(m.startAnim(), m.startBreath())
			}
		case "o":
			if m.status.Mode == "normal" {
				m.errMsg = ""
				if err := m.backend.Enter(true); err != nil {
					m.errMsg = err.Error()
					return m, nil
				}
				m.dryRun = false
				m.status = m.backend.Status()
				m.lidAnm.Close()
				return m, tea.Batch(m.startAnim(), m.startBreath())
			}
		case "t":
			if m.status.Mode != "normal" {
				m.errMsg = ""
				if err := m.backend.Thaw(); err != nil {
					m.errMsg = err.Error()
					return m, nil
				}
				m.status = m.backend.Status()
				m.lidAnm.Open()
				return m, m.startAnim()
			}
		case "p":
			m.prompts = NewPromptsModel(m.backend)
			m.screen = screenPrompts
			return m, nil
		case "s":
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

func (m *Model) resizeDrawer() {
	if m.width >= SplitRevealMinWidth {
		dw := 46
		if m.width < 110 {
			dw = 40
		}
		dh := m.height - 8
		if dh > 22 {
			dh = 22
		}
		m.drawer.SetSize(dw, dh)
	} else {
		dw := m.width - 8
		if dw > 52 {
			dw = 52
		}
		m.drawer.SetSize(dw, 14)
	}
}

func (m Model) View() string {
	theme := ThemeForMode(m.status.Mode)
	var content string

	switch m.screen {
	case screenWizard:
		content = m.wizard.View(theme)
	case screenPrompts:
		content = m.prompts.View(theme, false)
	default:
		hero := m.renderHero(theme)
		if m.drawerAnm.Progress() > 0.01 {
			dr := m.drawer.View(theme)
			content = ComposeHeroAndDrawer(hero, dr, m.drawerAnm.Progress(), m.width, m.height)
		} else {
			content = hero
		}
	}

	if m.width < CompactMinWidth || m.height < 18 {
		return lipgloss.Place(m.width, m.height, lipgloss.Center, lipgloss.Center, content)
	}
	bg := RenderBackdrop(theme, m.width, m.height)
	return CompositeCenter(bg, content, m.width, m.height)
}

func (m Model) renderHero(theme Theme) string {
	sleeping := m.status.Mode != "normal"
	artStyle := lipgloss.NewStyle().Foreground(theme.Accent)
	wordStyle := lipgloss.NewStyle().Foreground(theme.Bright).Bold(true)
	batStyle := lipgloss.NewStyle().Foreground(theme.Text)
	errStyle := lipgloss.NewStyle().Foreground(theme.Danger)

	var b strings.Builder
	b.WriteString(artStyle.Render(ClamshellFrame(m.lidAnm.Frame(), m.breathAnm.Phase(), sleeping)) + "\n\n")
	b.WriteString(wordStyle.Render(Wordmark(m.status.Mode)) + "\n\n")
	b.WriteString(batStyle.Render(BatteryBar(m.status.Battery, 10)) + "\n")

	if m.status.Mode == "normal" && m.status.Hotspot == "missing" {
		b.WriteString("\n" + theme.BadgeStyle().Render("HOTSPOT NOT FOUND") + "\n")
	}

	b.WriteString("\n")
	if m.status.Mode == "normal" {
		b.WriteString(theme.PillStyle(true).Render("e · enter coma"))
	} else {
		b.WriteString(theme.PillStyle(true).Render("t · thaw"))
	}

	if m.errMsg != "" {
		b.WriteString("\n\n" + errStyle.Render(m.errMsg))
	}

	cardW := 34
	if m.status.Mode == "normal" || m.status.Mode == "deep-coma" {
		cardW = 42
	}
	card := theme.CardStyle(cardW).Render(b.String())

	footerText := "v vitals · p prompts · s setup · q"
	if m.status.Mode == "normal" {
		footerText = "v vitals · d dry-run · o offline · p prompts · s setup · q"
	} else if m.drawerAnm.Open() {
		footerText = "v hide · ↑/↓ scroll · p prompts · s setup · q"
	}
	if m.opts.DemoMode != "" {
		footerText = fmt.Sprintf("demo:%s · %s", m.opts.DemoMode, footerText)
	}
	footer := theme.FooterStyle().Render(footerText)

	return lipgloss.JoinVertical(lipgloss.Center, card, "", footer)
}

func Run(b Backend, opts Options) error {
	p := tea.NewProgram(NewModel(b, opts), tea.WithAltScreen())
	_, err := p.Run()
	return err
}
