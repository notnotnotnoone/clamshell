package tui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

func (m Model) theme() Theme {
	t := ThemeForMode(m.status.Mode)
	if m.noColor {
		t.Backdrop, t.Plain = BackdropNone, true
	}
	return t
}

func (m Model) compact() bool {
	return m.width < CompactMinWidth || m.height < CompactMinHeight
}

func (m Model) View() string {
	if m.width <= 0 || m.height <= 0 {
		return ""
	}
	out := m.render(m.theme())
	if m.noColor {
		out = ansi.Strip(out)
	}
	return out
}

func (m Model) render(theme Theme) string {
	w, h, ripple := m.width, m.height, m.rippleAnm.State()
	footer := fitFooter(m.footer(), w)
	switch m.screen {
	case screenWizard:
		return RenderCard(theme, ripple, m.wizard.View(theme, w, h-2), footer, w, h)
	case screenPrompts:
		return RenderCard(theme, ripple, m.prompts.View(theme, w, h-2), footer, w, h)
	}

	drawerShown := m.drawerAnm.Progress() > 0.01
	switch {
	case drawerShown && !m.compact():
		l := m.syncDrawer(theme)
		bottom := make([]string, bottomVitalsRows)
		if m.hasVitals {
			bottom = BottomVitalsLines(m.vitals, theme, l.leftW)
		}
		return RenderVitals(theme, ripple, l, bottom, m.drawer.Lines(), m.drawerAnm.Progress(), footer, w, h)
	case drawerShown && m.errMsg == "":
		m.syncDrawer(theme)
		var rows []HeroLine
		for _, l := range m.drawer.Lines() {
			rows = append(rows, HeroLine{" " + l, "raw"})
		}
		return RenderPlain(theme, ripple, rows, footer, w, h)
	case inComa(m.status.Mode):
		return RenderPlain(theme, ripple, m.comaLines(min(w-4, 72), h-2), footer, w, h)
	case m.compact():
		return RenderPlain(theme, ripple, m.heroLines(w-4, h-2), footer, w, h)
	}
	return RenderHero(theme, ripple, m.heroLines(heroTextW, h-5), footer, w, h)
}

// syncDrawer sizes and fills the drawer for the current screen.
func (m *Model) syncDrawer(theme Theme) vitalsLayout {
	l := vitalsLayout{leftW: heroInnerW, split: m.width >= SplitRevealMinWidth}
	rows := m.height - 5
	switch {
	case m.compact():
		l.rightW, l.bodyH = max(1, m.width-2), max(1, m.height-2)
	case l.split:
		l.rightW = min(48, m.width-l.leftW-11)
		l.hero = m.heroLines(heroTextW, max(3, rows-1-bottomVitalsRows))
		l.contentH = min(rows, len(l.hero)+1+bottomVitalsRows+4)
		l.bodyH = l.contentH
	default:
		const under = bottomVitalsRows + 3 // the gaps and the divider
		l.rightW = l.leftW
		l.hero = m.heroLines(heroTextW, max(3, rows-under-10))
		l.bodyH = max(1, min(rows-under-len(l.hero), 24))
		l.contentH = len(l.hero) + under + l.bodyH
	}
	body := lipgloss.NewStyle().Foreground(theme.Muted).Render("Loading vitals…")
	if m.hasVitals {
		body = renderVitalsBody(m.vitals, m.dryRun, theme, l.rightW)
	}
	m.drawer.SetBody(body, l.rightW, l.bodyH)
	return l
}

// progressText says what is happening right now, or "" when nothing is.
func (m Model) progressText() string {
	switch {
	case m.loading:
		return "Checking…"
	case m.thawQueued || m.cancelling:
		return "Cancelling…"
	case m.pendingEnter || m.op == opEnter:
		return "Entering Coma…"
	case m.op == opThaw:
		return "Thawing…"
	case m.op == opAuto && m.autoWant:
		return "Turning Auto on…"
	case m.op == opAuto:
		return "Turning Auto off…"
	}
	return ""
}

func textLines(kind, s string, w int) []HeroLine {
	return toLines(kind, wrap(s, w, 3))
}

func toLines(kind string, lines []string) []HeroLine {
	var out []HeroLine
	for _, l := range lines {
		out = append(out, HeroLine{l, kind})
	}
	return out
}

func artLines(kind, art string) []HeroLine {
	return toLines(kind, strings.Split(art, "\n"))
}

// errorLines is the error and how to act on it, in at most rows lines.
func (m Model) errorLines(w, rows int) []HeroLine {
	if m.errMsg == "" {
		return nil
	}
	out := toLines("err", wrap(m.errMsg, w, max(1, rows-1)))
	return append(out, HeroLine{m.errRetry + "   esc dismiss", "note"})
}

// actionLines is the one thing to do or know right now.
func (m Model) actionLines(w int) []HeroLine {
	switch p := m.progressText(); {
	case p != "":
		return []HeroLine{{p, "lead"}}
	case inComa(m.status.Mode):
		return []HeroLine{{"t · thaw", "pill"}}
	case !m.status.Auto:
		return []HeroLine{{"a · turn on Auto", "pill"}}
	case m.lowBattery():
		return []HeroLine{{"Auto is on.", "lead"}}
	case m.status.Charging:
		return textLines("lead", "Auto is on. On battery, just close the lid.", w)
	}
	return textLines("lead", "Auto is on. Just close the lid.", w)
}

// lowBattery means that closing the lid cannot enter Coma, whatever Auto says.
func (m Model) lowBattery() bool {
	st := m.status
	return !st.Charging && st.Battery >= 0 && st.Battery <= st.BatteryCritical
}

func (m Model) detailLines(w int) []HeroLine {
	if inComa(m.status.Mode) || m.loading {
		return nil
	}
	agent := "○ No agent running"
	if m.status.AgentRunning {
		agent = "● Agent running"
	}
	var out []HeroLine
	add := func(kind, s string) { out = append(out, textLines(kind, s, w)...) }
	switch {
	case m.lowBattery():
		add("proc", agent)
		add("note", "Battery too low for Coma.")
		add("note", "The laptop will sleep.")
	case !m.status.Auto:
		add("note", "Once it is on, just close the lid.")
		add("proc", agent)
	case m.status.Charging:
		add("proc", agent)
		add("note", "Plugged in, the lid follows Windows settings.")
		if m.status.AgentRunning {
			add("note", "Press e to keep the agent working.")
		}
	case m.status.AgentRunning:
		add("proc", agent+". It will keep working.")
	default:
		add("proc", agent+". The laptop will sleep.")
	}
	switch m.status.Hotspot {
	case "ok":
		add("note", "Hotspot in range — ready to switch networks.")
	case "weak":
		add("note", "Your hotspot signal is weak.")
	case "missing":
		add("note", "Your hotspot is not in range.")
	}
	if m.status.Auto {
		add("note", "You can close this window.")
	}
	return out
}

// firstFit returns the richest version of a layout that fits in rows lines.
// Groups are separated by a blank line, except in the last two levels.
func firstFit(rows, levels int, at func(level int) [][]HeroLine) []HeroLine {
	var out []HeroLine
	for level := 0; level < levels; level++ {
		out = nil
		for _, group := range at(level) {
			if len(group) > 0 && len(out) > 0 && level < levels-2 {
				out = append(out, HeroLine{Kind: "blank"})
			}
			out = append(out, group...)
		}
		if len(out) <= rows {
			return out
		}
	}
	return out[:max(0, min(rows, len(out)))]
}

func (m Model) heroLines(w, rows int) []HeroLine {
	battery := []HeroLine{{BatteryBarWithLife(m.status.Battery, 10, clean(m.status.BatteryLife)), "battery"}}
	return firstFit(rows, 5, func(level int) [][]HeroLine {
		if level == 4 {
			if m.errMsg != "" {
				return [][]HeroLine{m.errorLines(w, rows)}
			}
			return [][]HeroLine{m.actionLines(w), battery}
		}
		var art []HeroLine
		if level == 0 {
			art = artLines("art", ClamshellFrame(m.lidAnm.Frame(), m.breathAnm.Phase(), inComa(m.status.Mode)))
		}
		title := artLines("wordmark", Wordmark(m.status.Mode))
		if level >= 2 || w < heroTextW {
			name := "CLAMSHELL"
			if inComa(m.status.Mode) {
				name = strings.ToUpper(strings.ReplaceAll(m.status.Mode, "-", " "))
			}
			title = []HeroLine{{name, "wordmark"}}
		}
		detail := m.detailLines(w)
		if m.errMsg != "" {
			detail = m.errorLines(w, 4)
		}
		return [][]HeroLine{art, title, battery, m.actionLines(w), detail}
	})
}

// comaLines is the quiet Coma screen: the shut lid, what keeps running, and the way out.
func (m Model) comaLines(w, rows int) []HeroLine {
	state := m.progressText()
	lid := state == "" && m.status.Mode != "critical"
	switch {
	case state == "Entering Coma…":
		state += " Press t to cancel."
	case state != "":
	case m.status.Mode == "critical":
		state = "Battery is critical. Press t to thaw."
	case m.status.Mode == "deep-coma":
		state = "Deep Coma is on. Press t to thaw."
	default:
		state = "Coma is on. Press t to thaw."
	}
	return firstFit(rows, 4, func(level int) [][]HeroLine {
		var art []HeroLine
		if level == 0 {
			art = artLines("art", ClamshellFrame(m.lidAnm.Frame(), m.breathAnm.Phase(), true))
		}
		procs := m.procLines(w, 4>>level)
		if level == 3 {
			procs = nil
		}
		last := textLines("lead", state, w)
		if lid && level < 3 {
			last = append(last, textLines("note", "You can close the lid. Opening it wakes everything.", w)...)
		}
		if m.status.CPUCap > 0 && m.status.CPUCap < 100 {
			cpu := fmt.Sprintf("CPU capped at %d%%", m.status.CPUCap)
			if m.status.Slowed > 0 {
				cpu += fmt.Sprintf(" · %d apps slowed", m.status.Slowed)
			}
			last = append(last, textLines("note", cpu+".", w)...)
		}
		if m.errMsg != "" {
			last = m.errorLines(w, 4-min(level, 2))
		}
		return [][]HeroLine{art, procs, last}
	})
}

// procLines lists the Protected Workload in at most limit rows.
func (m Model) procLines(w, limit int) []HeroLine {
	dot := "●"
	if !m.blinkOn {
		dot = "○"
	}
	if !m.hasVitals {
		return []HeroLine{{dot + " scanning…", "proc"}}
	}
	var rows []string
	for i, p := range m.vitals.Protected {
		item := dot + " " + clean(p.Name)
		if p.Count > 1 {
			item += fmt.Sprintf(" (%d)", p.Count)
		}
		last := len(rows) - 1
		switch {
		case last >= 0 && lipgloss.Width(rows[last]+item)+3 <= w:
			rows[last] += "   " + item
		case last+1 < limit:
			rows = append(rows, item)
		case last >= 0:
			more := fmt.Sprintf("   +%d more", len(m.vitals.Protected)-i)
			rows[last] = clip(rows[last], w-len(more)) + more
			return toLines("proc", rows)
		}
	}
	return toLines("proc", rows)
}

func (m Model) footer() []string {
	if m.quitting {
		return []string{"closing when this is done", "ctrl+c quit now"}
	}
	switch m.screen {
	case screenWizard:
		return m.wizard.Footer()
	case screenPrompts:
		return m.prompts.Footer()
	}
	if m.drawerAnm.Open() {
		if m.resting() {
			return []string{"paused to save battery", "↑/↓ resume", "q quit"}
		}
		if m.dryRun {
			return []string{"d hide", "↑/↓ scroll", "v live vitals", "q quit"}
		}
		return []string{"v hide", "↑/↓ scroll", "q quit"}
	}
	if inComa(m.status.Mode) {
		return []string{"t thaw", "v vitals", "q quit"}
	}
	items := []string{"e enter now", "v vitals", "d dry-run", "s setup", "q quit"}
	if m.status.Auto {
		items = append([]string{"a turn Auto off"}, items...)
	}
	return items
}
