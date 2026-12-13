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
	vp := viewport.New(42, 16)
	return DrawerModel{vp: vp, width: 46, height: 18}
}

func (d *DrawerModel) SetSize(w, h int) {
	if w < 24 {
		w = 24
	}
	if h < 8 {
		h = 8
	}
	d.width = w
	d.height = h
	d.vp.Width = w - 6
	d.vp.Height = h - 4
	if d.vp.Width < 16 {
		d.vp.Width = 16
	}
	if d.vp.Height < 4 {
		d.vp.Height = 4
	}
}

func (d *DrawerModel) SetVitals(v VitalsSnapshot, dryRun bool) {
	d.vitals = v
	d.dryRun = dryRun
	d.vp.SetContent(renderVitalsBody(v, dryRun, ThemeForMode("coma")))
}

func (d DrawerModel) Update(msg tea.Msg) (DrawerModel, tea.Cmd) {
	var cmd tea.Cmd
	d.vp, cmd = d.vp.Update(msg)
	return d, cmd
}

func (d DrawerModel) View(theme Theme) string {
	d.vp.SetContent(renderVitalsBody(d.vitals, d.dryRun, theme))
	return theme.DrawerStyle(d.width, d.height).Render(d.vp.View())
}

func renderVitalsBody(v VitalsSnapshot, dryRun bool, theme Theme) string {
	head := lipgloss.NewStyle().Foreground(theme.Bright).Bold(true)
	sub := lipgloss.NewStyle().Foreground(theme.Accent).Bold(true)
	dim := lipgloss.NewStyle().Foreground(theme.Muted)

	var b strings.Builder
	insight := v.Insight
	if insight == "" {
		insight = "Coma telemetry live"
	}
	b.WriteString(head.Render("✦ "+insight) + "\n")
	b.WriteString(dim.Render(strings.Repeat("─", 34)) + "\n\n")

	b.WriteString(sub.Render("PROTECTED WORKLOAD (ALIVE)") + "\n")
	if len(v.Protected) == 0 {
		b.WriteString(dim.Render("  none reported") + "\n")
	} else {
		for _, p := range v.Protected {
			b.WriteString(fmt.Sprintf("  ● %s\n", formatProcGroup(p)))
		}
	}

	b.WriteString("\n")
	bloatTitle := "FROZEN BLOAT"
	if dryRun {
		bloatTitle = "WOULD FREEZE BLOAT (DRY-RUN)"
	}
	b.WriteString(sub.Render(fmt.Sprintf("%s (%d)", bloatTitle, countProcs(v.Frozen))) + "\n")
	if len(v.Frozen) == 0 {
		b.WriteString(dim.Render("  none") + "\n")
	} else {
		for _, p := range v.Frozen {
			b.WriteString(fmt.Sprintf("  ❄ %s\n", formatProcGroup(p)))
		}
	}
	for _, p := range v.Throttled {
		b.WriteString(fmt.Sprintf("  ~ %s (EcoQoS)\n", formatProcGroup(p)))
	}
	b.WriteString(fmt.Sprintf("  ☠ %d Zombie(s) reaped\n", v.ZombiesReaped))

	b.WriteString("\n")
	b.WriteString(sub.Render("NETWORK / HOTSPOT") + "\n")
	ssid := v.Net.SSID
	if ssid == "" {
		ssid = "—"
	}
	b.WriteString(fmt.Sprintf("  %s %s %ddBm\n", ssid, signalBars(v.Net.SignalPct), v.Net.Dbm))
	if v.Net.PingMS > 0 {
		b.WriteString(fmt.Sprintf("  Ping %dms · Hold %ds\n", v.Net.PingMS, v.Net.HoldInSec))
	} else {
		b.WriteString(fmt.Sprintf("  Ping — · Hold %ds\n", v.Net.HoldInSec))
	}
	disc := v.Net.DiscordStatus
	if disc == "" {
		disc = "not configured"
	}
	b.WriteString(fmt.Sprintf("  Discord: %s\n", disc))

	b.WriteString("\n")
	b.WriteString(sub.Render("POWER") + "\n")
	plan := v.Power.PlanName
	if plan == "" {
		plan = "—"
	}
	b.WriteString(fmt.Sprintf("  Plan: %s · CPU %d%%\n", plan, v.Power.CPUCap))
	if v.Power.Uptime != "" {
		b.WriteString(fmt.Sprintf("  In Coma: %s\n", v.Power.Uptime))
	}
	return b.String()
}

func formatProcGroup(p ProcessGroup) string {
	s := p.Name
	if p.Count > 1 {
		s = fmt.Sprintf("%s (×%d)", s, p.Count)
	}
	if p.Role != "" && p.Role != "bloat" && p.Role != "EcoQoS" {
		s += " · " + p.Role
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
		return lipgloss.JoinHorizontal(lipgloss.Center, hero, "  ", clipped)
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
	return lipgloss.JoinVertical(lipgloss.Center, hero, "", clipped)
}

func clipHorizontal(s string, maxCols int) string {
	return lipgloss.NewStyle().MaxWidth(maxCols).Render(s)
}
