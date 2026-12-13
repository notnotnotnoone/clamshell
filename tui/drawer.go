package tui

import (
	"fmt"
	"math"
	"strings"

	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

const (
	SplitRevealMinWidth = 96
	CompactMinWidth     = 60
)

type DrawerModel struct {
	vp     viewport.Model
	vitals VitalsSnapshot
	dryRun bool
	width  int
	height int
}

func NewDrawer() DrawerModel {
	vp := viewport.New(46, 18)
	return DrawerModel{vp: vp, width: 52, height: 22}
}

func (d *DrawerModel) SetSize(w, h int) {
	if w < 28 {
		w = 28
	}
	if h < 10 {
		h = 10
	}
	d.width = w
	d.height = h
	d.vp.Width = w - 6
	d.vp.Height = h - 4
	if d.vp.Width < 20 {
		d.vp.Width = 20
	}
	if d.vp.Height < 6 {
		d.vp.Height = 6
	}
}

func (d *DrawerModel) SetVitals(v VitalsSnapshot, dryRun bool) {
	d.vitals = v
	d.dryRun = dryRun
	d.vp.SetContent(renderVitalsBody(v, dryRun, ThemeForMode("coma"), d.vp.Width))
}

func (d DrawerModel) Update(msg tea.Msg) (DrawerModel, tea.Cmd) {
	var cmd tea.Cmd
	d.vp, cmd = d.vp.Update(msg)
	return d, cmd
}

func (d DrawerModel) View(theme Theme) string {
	d.vp.SetContent(renderVitalsBody(d.vitals, d.dryRun, theme, d.vp.Width))
	return theme.DrawerStyle(d.width, d.height).Render(d.vp.View())
}

func renderVitalsBody(v VitalsSnapshot, dryRun bool, theme Theme, innerW int) string {
	if innerW < 24 {
		innerW = 24
	}
	head := lipgloss.NewStyle().Foreground(theme.Bright).Bold(true)
	sec := lipgloss.NewStyle().Foreground(theme.Muted).Bold(true)
	val := lipgloss.NewStyle().Foreground(theme.Text)
	acc := lipgloss.NewStyle().Foreground(theme.Accent)
	dim := lipgloss.NewStyle().Foreground(theme.Muted)
	rule := dim.Render(strings.Repeat("─", innerW))

	var b strings.Builder

	// Top insight line
	insight := v.Insight
	if insight == "" {
		insight = "Telemetry live"
	}
	b.WriteString(head.Render(insight) + "\n")
	b.WriteString(rule + "\n\n")

	// Protected Workload
	b.WriteString(sec.Render("PROTECTED WORKLOAD") + "\n")
	if len(v.Protected) == 0 {
		b.WriteString(dim.Render("  none") + "\n")
	} else {
		for _, p := range v.Protected {
			b.WriteString(fmt.Sprintf("  %s  %s\n", acc.Render("●"), val.Render(formatProcGroup(p))))
		}
	}

	b.WriteString("\n")
	bloatHeader := fmt.Sprintf("FROZEN BLOAT · %d", countProcs(v.Frozen))
	if dryRun {
		bloatHeader = fmt.Sprintf("WOULD FREEZE BLOAT (DRY-RUN) · %d", countProcs(v.Frozen))
	}
	b.WriteString(sec.Render(bloatHeader) + "\n")
	if len(v.Frozen) == 0 {
		b.WriteString(dim.Render("  none") + "\n")
	} else {
		for _, p := range v.Frozen {
			b.WriteString(fmt.Sprintf("  %s  %s\n", dim.Render("❄"), val.Render(formatProcGroup(p))))
		}
	}
	for _, p := range v.Throttled {
		b.WriteString(fmt.Sprintf("  %s  %s %s\n", acc.Render("~"), val.Render(formatProcGroup(p)), dim.Render("EcoQoS")))
	}
	if v.ZombiesReaped > 0 {
		b.WriteString(fmt.Sprintf("  %s  %s\n", dim.Render("☠"), dim.Render(fmt.Sprintf("%d Zombie(s) reaped", v.ZombiesReaped))))
	} else {
		b.WriteString(fmt.Sprintf("  %s  %s\n", dim.Render("☠"), dim.Render("0 Zombies reaped")))
	}

	b.WriteString("\n" + rule + "\n\n")

	// Network / Hotspot
	b.WriteString(sec.Render("NETWORK / HOTSPOT") + "\n")
	ssid := v.Net.SSID
	if ssid == "" {
		ssid = "—"
	}
	b.WriteString(fmt.Sprintf("  %-14s %s %ddBm\n", val.Render(ssid), acc.Render(signalBars(v.Net.SignalPct)), v.Net.Dbm))
	if v.Net.PingMS > 0 {
		b.WriteString(dim.Render(fmt.Sprintf("  ping %dms   hold %ds", v.Net.PingMS, v.Net.HoldInSec)) + "\n")
	} else {
		b.WriteString(dim.Render(fmt.Sprintf("  ping —      hold %ds", v.Net.HoldInSec)) + "\n")
	}
	disc := v.Net.DiscordStatus
	if disc == "" {
		disc = "not configured"
	}
	b.WriteString(dim.Render(fmt.Sprintf("  discord     %s", disc)) + "\n")

	b.WriteString("\n")

	// Power
	b.WriteString(sec.Render("POWER") + "\n")
	plan := v.Power.PlanName
	if plan == "" {
		plan = "—"
	}
	b.WriteString(fmt.Sprintf("  %s   %s\n", val.Render(plan), acc.Render(fmt.Sprintf("CPU %d%%", v.Power.CPUCap))))
	if v.Power.Uptime != "" {
		b.WriteString(dim.Render(fmt.Sprintf("  in coma     %s", v.Power.Uptime)) + "\n")
	}
	return b.String()
}

func formatProcGroup(p ProcessGroup) string {
	s := p.Name
	if p.Count > 1 {
		s = fmt.Sprintf("%s ×%d", s, p.Count)
	}
	if p.Role != "" && p.Role != "bloat" && p.Role != "EcoQoS" && p.Role != "alive" {
		s += "  " + p.Role
	}
	return s
}

func countProcs(gs []ProcessGroup) int {
	total := 0
	for _, g := range gs {
		if g.Count <= 0 {
			total++
		} else {
			total += g.Count
		}
	}
	return total
}

func signalBars(pct int) string {
	switch {
	case pct >= 80:
		return "▂▄▆█"
	case pct >= 60:
		return "▂▄▆░"
	case pct >= 35:
		return "▂▄░░"
	case pct > 0:
		return "▂░░░"
	default:
		return "░░░░"
	}
}

// ComposeHeroAndDrawer combines the hero card and animated drawer.
// progress in [0, 1] animates horizontal Split Reveal when termWidth >= SplitRevealMinWidth,
// or vertical downward unfold when termWidth < SplitRevealMinWidth.
func ComposeHeroAndDrawer(hero, drawer string, progress float64, termWidth, termHeight int) string {
	if progress <= 0.01 {
		return hero
	}
	if progress > 1 {
		progress = 1
	}

	if termWidth >= SplitRevealMinWidth {
		fullW := lipgloss.Width(drawer)
		visW := int(math.Round(float64(fullW) * progress))
		if visW < 2 {
			return hero
		}
		clipped := clipHorizontal(drawer, visW)
		return lipgloss.JoinHorizontal(lipgloss.Center, hero, " ", clipped)
	}

	lines := strings.Split(drawer, "\n")
	visH := int(math.Round(float64(len(lines)) * progress))
	if visH < 1 {
		return hero
	}
	if visH > len(lines) {
		visH = len(lines)
	}
	clipped := strings.Join(lines[:visH], "\n")
	return lipgloss.JoinVertical(lipgloss.Center, hero, clipped)
}

func clipHorizontal(s string, maxCols int) string {
	return lipgloss.NewStyle().MaxWidth(maxCols).Render(s)
}
