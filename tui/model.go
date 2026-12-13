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
	rippleAnm RippleAnim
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

func scheduleAnim() tea.Cmd {
	return tea.Tick(animInterval, func(time.Time) tea.Msg { return animTickMsg{} })
}

func scheduleBreath() tea.Cmd {
	return tea.Tick(breathInterval, func(time.Time) tea.Msg { return breathTickMsg{} })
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
		if dActive || lActive || rActive {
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
			m.rippleAnm.Trigger(ThemeForMode(prevMode), ThemeForMode(m.status.Mode))
			if cmd := m.startAnim(); cmd != nil {
				cmds = append(cmds, cmd)
			}
			if cmd := m.startBreath(); cmd != nil {
				cmds = append(cmds, cmd)
			}
		} else if prevMode != "normal" && m.status.Mode == "normal" {
			m.lidAnm.Open()
			m.rippleAnm.Trigger(ThemeForMode(prevMode), ThemeForMode("normal"))
			if cmd := m.startAnim(); cmd != nil {
				cmds = append(cmds, cmd)
			}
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

	if k, ok := msg.(tea.KeyMsg); ok {
		switch k.String() {
		case "q":
			return m, tea.Quit
		case "v":
			m.errMsg = ""
			m.dryRun = false
			nextOpen := !m.drawerAnm.Open()
			m.drawerAnm.SetOpen(nextOpen)
			if nextOpen {
				m.vitals = m.backend.InspectVitals(false)
				m.drawer.SetVitals(m.vitals, false)
			}
			cmd := m.startAnim()
			return m, cmd
		case "d":
			if m.status.Mode == "normal" {
				m.errMsg = ""
				m.dryRun = true
				m.vitals = m.backend.InspectVitals(true)
				m.drawer.SetVitals(m.vitals, true)
				m.drawerAnm.SetOpen(true)
				cmd := m.startAnim()
				return m, cmd
			}
		case "e", "o":
			if m.status.Mode == "normal" {
				offline := k.String() == "o"
				m.errMsg = ""
				prevTheme := ThemeForMode(m.status.Mode)
				if err := m.backend.Enter(offline); err != nil {
					m.errMsg = err.Error()
					return m, nil
				}
				m.dryRun = false
				m.status = m.backend.Status()
				if m.status.Mode == "normal" {
					m.status.Mode = "coma"
				}
				m.lidAnm.Close()
				m.rippleAnm.Trigger(prevTheme, ThemeForMode(m.status.Mode))
				cmdA := m.startAnim()
				cmdB := m.startBreath()
				return m, tea.Batch(cmdA, cmdB)
			}
		case "t":
			if m.status.Mode != "normal" {
				m.errMsg = ""
				prevTheme := ThemeForMode(m.status.Mode)
				if err := m.backend.Thaw(); err != nil {
					m.errMsg = err.Error()
					return m, nil
				}
				m.status = m.backend.Status()
				m.lidAnm.Open()
				m.rippleAnm.Trigger(prevTheme, ThemeForMode("normal"))
				cmd := m.startAnim()
				return m, cmd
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
				if next == "normal" {
					m.lidAnm.Open()
				} else {
					m.lidAnm.Close()
				}
				m.rippleAnm.Trigger(prevTheme, ThemeForMode(next))
				cmdA := m.startAnim()
				if next != "normal" {
					cmdB := m.startBreath()
					return m, tea.Batch(cmdA, cmdB)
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

func (m *Model) resizeDrawer() {
	if m.width >= SplitRevealMinWidth {
		dw := 50
		if m.width < 112 {
			dw = 44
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
			if m.width < CompactMinWidth || m.height < 18 {
				block := lipgloss.JoinVertical(lipgloss.Center, m.renderHeroCard(theme), "", theme.FooterStyle().Render(footer))
				return lipgloss.Place(m.width, m.height, lipgloss.Center, lipgloss.Center, block)
			}
			// Borderless floating hero directly on the full-screen 5-stop gradient (zero black box!).
			return RenderFloatingHero(theme, m.rippleAnm.State(), m.heroLines(), footer, m.width, m.height)
		}
		hero := m.renderHeroCard(theme)
		dr := m.drawer.View(theme)
		content := ComposeHeroAndDrawer(hero, dr, m.drawerAnm.Progress(), m.width, m.height)
		if m.width < CompactMinWidth || m.height < 18 {
			block := lipgloss.JoinVertical(lipgloss.Center, content, "", theme.FooterStyle().Render(footer))
			return lipgloss.Place(m.width, m.height, lipgloss.Center, lipgloss.Center, block)
		}
		return RenderScene(theme, m.rippleAnm.State(), content, footer, m.width, m.height)
	}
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
	lines = append(lines, HeroLine{Text: BatteryBar(m.status.Battery, 10), Kind: "battery"})
	if m.status.Mode == "normal" && m.status.Hotspot == "missing" {
		lines = append(lines, HeroLine{Kind: "blank"})
		lines = append(lines, HeroLine{Text: "HOTSPOT NOT FOUND", Kind: "badge"})
	}
	lines = append(lines, HeroLine{Kind: "blank"})
	if m.status.Mode == "normal" {
		lines = append(lines, HeroLine{Text: "e · enter coma", Kind: "pill"})
	} else {
		lines = append(lines, HeroLine{Text: "t · thaw", Kind: "pill"})
	}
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
	return "v vitals     p prompts     s setup     q"
}

func (m Model) renderHeroCard(theme Theme) string {
	sleeping := m.status.Mode != "normal"
	artStyle := lipgloss.NewStyle().Foreground(theme.Accent).Background(theme.Surface)
	batStyle := lipgloss.NewStyle().Foreground(theme.Text).Background(theme.Surface)
	errStyle := lipgloss.NewStyle().Foreground(theme.Danger).Background(theme.Surface)

	var b strings.Builder
	b.WriteString(artStyle.Render(ClamshellFrame(m.lidAnm.Frame(), m.breathAnm.Phase(), sleeping)) + "\n\n")
	b.WriteString(RenderGradientText(Wordmark(m.status.Mode), theme) + "\n\n")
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

	cardW := 32
	switch m.status.Mode {
	case "normal":
		cardW = 51
	case "deep-coma":
		cardW = 47
	case "critical":
		cardW = 41
	}
	return theme.CardStyle(cardW).Render(b.String())
}

func Run(b Backend, opts Options) error {
	p := tea.NewProgram(NewModel(b, opts), tea.WithAltScreen())
	_, err := p.Run()
	return err
}
