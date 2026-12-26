package tui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

const (
	SplitRevealMinWidth = 96
	CompactMinWidth     = 60
	CompactMinHeight    = 18
)

// DrawerModel only remembers the scroll position. Content is set again before every use.
type DrawerModel struct {
	vp viewport.Model
}

func NewDrawer() DrawerModel {
	vp := viewport.New(46, 18)
	vp.SetHorizontalStep(0)
	return DrawerModel{vp: vp}
}

func (d *DrawerModel) SetBody(body string, w, h int) {
	d.vp.Width = max(1, w)
	d.vp.Height = max(1, h)
	d.vp.SetContent(body)
	d.vp.SetYOffset(d.vp.YOffset)
}

func (d DrawerModel) Update(msg tea.Msg) (DrawerModel, tea.Cmd) {
	var cmd tea.Cmd
	d.vp, cmd = d.vp.Update(msg)
	return d, cmd
}

func (d DrawerModel) Lines() []string {
	return strings.Split(d.vp.View(), "\n")
}

func renderVitalsBody(v VitalsSnapshot, dryRun bool, theme Theme, innerW int) string {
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
	b.WriteString(head.Render(clip(clean(insight), innerW)) + "\n")
	b.WriteString(rule + "\n")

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
	bloatHeader := "WOULD FREEZE BLOAT"
	if dryRun {
		bloatHeader += " (DRY-RUN)"
	} else if v.InComa {
		bloatHeader = "FROZEN BLOAT"
	}
	b.WriteString(sec.Render(fmt.Sprintf("%s · %d", bloatHeader, countProcs(v.Frozen))) + "\n")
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

	b.WriteString(rule + "\n")

	// Network / Hotspot
	b.WriteString(sec.Render("NETWORK / HOTSPOT") + "\n")
	ssid := clean(v.Net.SSID)
	if ssid == "" {
		ssid = "disconnected"
	}
	b.WriteString(fmt.Sprintf("  %s %s %s\n", val.Render(pad(ssid, 14)), acc.Render(signalBars(v.Net.SignalPct)), dim.Render(fmt.Sprintf("%ddBm", v.Net.Dbm))))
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

	if len(v.Net.Networks) > 0 {
		b.WriteString(sec.Render(fmt.Sprintf("VISIBLE NETWORKS · %d", len(v.Net.Networks))) + "\n")
		limit := len(v.Net.Networks)
		if limit > 5 {
			limit = 5
		}
		nameW := max(10, min(18, innerW-22))
		for _, nw := range v.Net.Networks[:limit] {
			tag := ""
			if nw.IsCurrent {
				tag = " " + acc.Render("[live]")
			} else if nw.IsTarget {
				tag = " " + acc.Render("[want]")
			}
			band := ""
			if bnd := compactBand(nw.Band); bnd != "" {
				band = " " + dim.Render(bnd)
			}
			b.WriteString(fmt.Sprintf("  %s %s %s%s%s\n",
				acc.Render(signalBars(nw.SignalPct)),
				val.Render(pad(clean(nw.SSID), nameW)),
				val.Render(fmt.Sprintf("%3d%%", nw.SignalPct)),
				band,
				tag,
			))
		}
		if len(v.Net.Networks) > limit {
			b.WriteString(dim.Render(fmt.Sprintf("  +%d more network(s)", len(v.Net.Networks)-limit)) + "\n")
		}
	}

	b.WriteString("\n")

	// Power & System
	b.WriteString(sec.Render("POWER & SYSTEM") + "\n")
	plan := clip(clean(v.Power.PlanName), 20)
	if plan == "" {
		plan = "—"
	}
	cpuLoadStr := "—"
	if v.Power.CPULoadPct >= 0 {
		cpuLoadStr = fmt.Sprintf("%d%%", v.Power.CPULoadPct)
	}
	b.WriteString(fmt.Sprintf("  %s   %s\n", val.Render(plan), acc.Render(fmt.Sprintf("CPU %s / cap %d%%", cpuLoadStr, v.Power.CPUCap))))

	if v.Power.RAMTotalGB > 0 {
		b.WriteString(fmt.Sprintf("  RAM  %s\n", val.Render(fmt.Sprintf("%.1f / %.1f GB (%d%%)", v.Power.RAMUsedGB, v.Power.RAMTotalGB, v.Power.RAMUsedPct))))
	}

	b.WriteString(fmt.Sprintf("  Draw %s   Left %s\n", val.Render(formatWattRate(v.Power)), val.Render(defaultDash(v.Power.RemainingText))))

	if v.Power.FullChargeWh > 0 {
		healthStr := "—"
		if v.Power.HealthPct > 0 {
			healthStr = fmt.Sprintf("%d%%", v.Power.HealthPct)
		}
		b.WriteString(fmt.Sprintf("  Batt %s   Health %s\n", val.Render(fmt.Sprintf("%.1f/%.1f Wh", v.Power.RemainingWh, v.Power.FullChargeWh)), acc.Render(healthStr)))
	}

	if v.Power.Uptime != "" {
		b.WriteString(dim.Render(fmt.Sprintf("  in coma     %s", v.Power.Uptime)))
	}
	return strings.TrimRight(b.String(), "\n")
}

func formatProcGroup(p ProcessGroup) string {
	s := clean(p.Name)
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

func defaultDash(s string) string {
	if strings.TrimSpace(s) == "" {
		return "—"
	}
	return s
}

func compactBand(b string) string {
	s := strings.TrimSpace(b)
	switch s {
	case "5 GHz":
		return "5G"
	case "2.4 GHz":
		return "2.4G"
	case "6 GHz":
		return "6G"
	default:
		return s
	}
}

func formatWattRate(p PowerSnapshot) string {
	if p.RateWatts < -0.05 {
		return fmt.Sprintf("-%.1fW out", -p.RateWatts)
	}
	if p.RateWatts > 0.05 {
		return fmt.Sprintf("+%.1fW in", p.RateWatts)
	}
	if p.Charging {
		return "AC chg"
	}
	return "—"
}

func styledMeter(pct int, width int, acc, dim lipgloss.Style) string {
	if width < 4 {
		width = 4
	}
	if pct < 0 {
		return dim.Render(strings.Repeat("─", width))
	}
	if pct > 100 {
		pct = 100
	}
	filled := (pct * width) / 100
	return acc.Render(strings.Repeat("━", filled)) + dim.Render(strings.Repeat("─", width-filled))
}

const bottomVitalsRows = 7

// BottomVitalsLines returns the telemetry lines shown under the hero while the drawer is open.
func BottomVitalsLines(v VitalsSnapshot, theme Theme, innerW int) []string {
	sec := lipgloss.NewStyle().Foreground(theme.Muted).Bold(true)
	lbl := lipgloss.NewStyle().Foreground(theme.Muted)
	val := lipgloss.NewStyle().Foreground(theme.Text)
	acc := lipgloss.NewStyle().Foreground(theme.Accent)
	dim := lipgloss.NewStyle().Foreground(theme.Muted)

	cpuStr := "—"
	if v.Power.CPULoadPct >= 0 {
		cpuStr = fmt.Sprintf("%2d%%", v.Power.CPULoadPct)
	}
	ramStr := "—"
	if v.Power.RAMTotalGB > 0 {
		ramStr = fmt.Sprintf("%.1f/%.0fG %2d%%", v.Power.RAMUsedGB, v.Power.RAMTotalGB, v.Power.RAMUsedPct)
	}
	pwrStr := fmt.Sprintf("%s · %s", formatWattRate(v.Power), defaultDash(v.Power.RemainingText))
	batStr := "—"
	if v.Power.FullChargeWh > 0 {
		hp := "—"
		if v.Power.HealthPct > 0 {
			hp = fmt.Sprintf("%d%% hp", v.Power.HealthPct)
		}
		batStr = fmt.Sprintf("%.1f/%.1f Wh · %s", v.Power.RemainingWh, v.Power.FullChargeWh, hp)
	} else if v.Power.HealthPct > 0 {
		batStr = fmt.Sprintf("%d%% health", v.Power.HealthPct)
	}

	ssid := clip(clean(v.Net.SSID), 14)
	if ssid == "" {
		ssid = "offline"
	}
	ping := "—"
	if v.Net.PingMS > 0 {
		ping = fmt.Sprintf("%dms", v.Net.PingMS)
	}
	netCount := len(v.Net.Networks)
	netStr := fmt.Sprintf("%s %s %s · %d net", ssid, signalBars(v.Net.SignalPct), ping, netCount)
	if netCount != 1 {
		netStr += "s"
	}

	return []string{
		sec.Render("SYSTEM & POWER VITALS"),
		dim.Render(strings.Repeat("─", innerW)),
		fmt.Sprintf("%s %s %s %s",
			lbl.Render("CPU "),
			styledMeter(v.Power.CPULoadPct, 8, acc, dim),
			val.Render(cpuStr),
			dim.Render(fmt.Sprintf("cap %d%%", v.Power.CPUCap)),
		),
		fmt.Sprintf("%s %s %s",
			lbl.Render("RAM "),
			styledMeter(v.Power.RAMUsedPct, 8, acc, dim),
			val.Render(ramStr),
		),
		fmt.Sprintf("%s %s", lbl.Render("PWR "), val.Render(pwrStr)),
		fmt.Sprintf("%s %s", lbl.Render("BAT "), val.Render(batStr)),
		fmt.Sprintf("%s %s", lbl.Render("NET "), val.Render(netStr)),
	}
}
