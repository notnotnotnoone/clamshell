package tui

import (
	"fmt"
	"math"
	"strings"

	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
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
	d.vp.Width = w - 4
	d.vp.Height = h - 2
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
	d.vp.Style = lipgloss.NewStyle().Background(theme.Surface).Foreground(theme.Text)
	d.vp.SetContent(renderVitalsBodyOpts(d.vitals, d.dryRun, theme, d.vp.Width, true))
	return theme.DrawerStyle(d.width, d.height).Render(d.vp.View())
}

// BodyLines renders the scrollable vitals drawer content as foreground-only lines
// sized to innerW × visH so the frosted-glass bento renderer can paint per-row gradients.
func (d *DrawerModel) BodyLines(theme Theme, innerW, visH int) []string {
	if innerW < 24 {
		innerW = 24
	}
	if visH < 6 {
		visH = 6
	}
	d.vp.Width = innerW
	d.vp.Height = visH
	d.vp.Style = lipgloss.NewStyle().Foreground(theme.Text)
	d.vp.SetContent(renderVitalsBodyOpts(d.vitals, d.dryRun, theme, innerW, false))
	return strings.Split(d.vp.View(), "\n")
}

// paintSurfaceLines ensures every line inside a panel carries the exact Surface RGB background
// across leading indents, inner gaps, and trailing padding up to innerW (zero terminal-grey bleed).
func paintSurfaceLines(body string, innerW int, surface lipgloss.Color) string {
	useANSI := strings.Contains(lipgloss.NewStyle().Background(surface).Render(" "), "\x1b[")
	surf := parseHexRGB(string(surface))
	bgSeq := fmt.Sprintf("\x1b[48;2;%d;%d;%dm", surf.R, surf.G, surf.B)

	lines := strings.Split(body, "\n")
	for i, line := range lines {
		visW := lipgloss.Width(line)
		pad := innerW - visW
		if pad < 0 {
			pad = 0
		}
		if useANSI {
			painted := strings.ReplaceAll(line, "\x1b[0m", "\x1b[0m"+bgSeq)
			lines[i] = bgSeq + painted + strings.Repeat(" ", pad) + "\x1b[0m"
		} else {
			lines[i] = line + strings.Repeat(" ", pad)
		}
	}
	return strings.Join(lines, "\n")
}

func renderVitalsBody(v VitalsSnapshot, dryRun bool, theme Theme, innerW int) string {
	return renderVitalsBodyOpts(v, dryRun, theme, innerW, true)
}

func renderVitalsBodyOpts(v VitalsSnapshot, dryRun bool, theme Theme, innerW int, paintBG bool) string {
	if innerW < 24 {
		innerW = 24
	}
	head := lipgloss.NewStyle().Foreground(theme.Bright).Bold(true)
	sec := lipgloss.NewStyle().Foreground(theme.Muted).Bold(true)
	val := lipgloss.NewStyle().Foreground(theme.Text)
	acc := lipgloss.NewStyle().Foreground(theme.Accent)
	dim := lipgloss.NewStyle().Foreground(theme.Muted)
	if paintBG {
		head = head.Background(theme.Surface)
		sec = sec.Background(theme.Surface)
		val = val.Background(theme.Surface)
		acc = acc.Background(theme.Surface)
		dim = dim.Background(theme.Surface)
	}
	rule := dim.Render(strings.Repeat("─", innerW))

	var b strings.Builder

	// Top insight line
	insight := v.Insight
	if insight == "" {
		insight = "Telemetry live"
	}
	b.WriteString(head.Render(insight) + "\n")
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

	b.WriteString(rule + "\n")

	// Network / Hotspot
	b.WriteString(sec.Render("NETWORK / HOTSPOT") + "\n")
	ssid := v.Net.SSID
	if ssid == "" {
		ssid = "disconnected"
	}
	b.WriteString(fmt.Sprintf("  %-14s %s %s\n", val.Render(ssid), acc.Render(signalBars(v.Net.SignalPct)), dim.Render(fmt.Sprintf("%ddBm", v.Net.Dbm))))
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
		nameW := innerW - 22
		if nameW < 10 {
			nameW = 10
		}
		if nameW > 18 {
			nameW = 18
		}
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
			name := nw.SSID
			if len([]rune(name)) > nameW {
				r := []rune(name)
				name = string(r[:nameW-1]) + "…"
			}
			paddedName := fmt.Sprintf("%-*s", nameW, name)
			b.WriteString(fmt.Sprintf("  %s %s %s%s%s\n",
				acc.Render(signalBars(nw.SignalPct)),
				val.Render(paddedName),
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
	plan := v.Power.PlanName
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
	body := strings.TrimRight(b.String(), "\n")
	if !paintBG {
		return body
	}
	return paintSurfaceLines(body, innerW, theme.Surface)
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
	if maxCols <= 0 {
		return ""
	}
	lines := strings.Split(s, "\n")
	for i, line := range lines {
		lines[i] = ansi.Truncate(line, maxCols, "")
	}
	return strings.Join(lines, "\n")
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

func renderBottomVitalsLines(v VitalsSnapshot, theme Theme, innerW int, paintBG bool) []string {
	if innerW < 28 {
		innerW = 28
	}
	sec := lipgloss.NewStyle().Foreground(theme.Muted).Bold(true)
	lbl := lipgloss.NewStyle().Foreground(theme.Muted)
	val := lipgloss.NewStyle().Foreground(theme.Text)
	acc := lipgloss.NewStyle().Foreground(theme.Accent)
	dim := lipgloss.NewStyle().Foreground(theme.Muted)
	if paintBG {
		sec = sec.Background(theme.Surface)
		lbl = lbl.Background(theme.Surface)
		val = val.Background(theme.Surface)
		acc = acc.Background(theme.Surface)
		dim = dim.Background(theme.Surface)
	}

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

	ssid := v.Net.SSID
	if ssid == "" {
		ssid = "offline"
	}
	if len(ssid) > 14 {
		ssid = ssid[:13] + "…"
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

// BottomVitalsLines returns the 7 foreground-only telemetry lines for the frosted bento box.
func BottomVitalsLines(v VitalsSnapshot, theme Theme, innerW int) []string {
	return renderBottomVitalsLines(v, theme, innerW, false)
}

// RenderBottomVitalsCard renders the live CPU, RAM, Power Draw, Battery Health, and Network summary
// card placed directly below the hero card inside the expanded Vitals layout.
func RenderBottomVitalsCard(v VitalsSnapshot, theme Theme, cardWidth int, compact bool) string {
	innerW := cardWidth - 4
	if innerW < 28 {
		innerW = 28
	}
	body := strings.Join(renderBottomVitalsLines(v, theme, innerW, true), "\n")
	painted := paintSurfaceLines(body, innerW, theme.Surface)

	s := lipgloss.NewStyle().
		Width(cardWidth).
		Background(theme.Surface).
		Foreground(theme.Text).
		Border(lipgloss.RoundedBorder()).
		BorderForeground(theme.Border).
		BorderBackground(theme.Surface).
		Align(lipgloss.Left)
	if compact {
		s = s.Padding(0, 2)
	} else {
		s = s.Padding(1, 2)
	}
	return s.Render(painted)
}

func unfoldVerticalCard(card string, progress float64) string {
	if progress >= 0.99 {
		return card
	}
	lines := strings.Split(card, "\n")
	if len(lines) <= 2 {
		return card
	}
	vis := int(math.Round(float64(len(lines)) * progress))
	if vis < 2 {
		return ""
	}
	if vis >= len(lines) {
		return card
	}
	// Keep top (vis-1) lines + bottom rounded border so unfolding never shows a severed box.
	out := make([]string, 0, vis)
	out = append(out, lines[:vis-1]...)
	out = append(out, lines[len(lines)-1])
	return strings.Join(out, "\n")
}

// ComposeVitalsDashboard combines hero + bottom telemetry on the left and the drawer on the right
// inside the theme-outlined outer container.
func ComposeVitalsDashboard(hero, bottomCard, drawer string, progress float64, termWidth, termHeight int, theme Theme) string {
	if progress <= 0.01 {
		return hero
	}
	if progress > 1 {
		progress = 1
	}

	if termWidth >= SplitRevealMinWidth {
		unfoldedBottom := unfoldVerticalCard(bottomCard, progress)
		leftCol := hero
		if unfoldedBottom != "" {
			leftCol = lipgloss.JoinVertical(lipgloss.Center, hero, unfoldedBottom)
		}
		fullW := lipgloss.Width(drawer)
		visW := int(math.Round(float64(fullW) * progress))
		if visW < 2 {
			return theme.VitalsFrameStyle().Render(leftCol)
		}
		clipped := clipHorizontal(drawer, visW)
		lh := lipgloss.Height(leftCol)
		rh := lipgloss.Height(clipped)
		if rh > lh && progress < 0.99 {
			// Match right drawer visible height smoothly during vertical unfold.
			dLines := strings.Split(clipped, "\n")
			if lh >= 2 && lh < len(dLines) {
				trimmed := make([]string, 0, lh)
				trimmed = append(trimmed, dLines[:lh-1]...)
				trimmed = append(trimmed, dLines[len(dLines)-1])
				clipped = strings.Join(trimmed, "\n")
				rh = lh
			}
		}
		gapH := lh
		if rh > gapH {
			gapH = rh
		}
		gap := lipgloss.NewStyle().Background(theme.Surface).Height(gapH).Render(" ")
		joined := lipgloss.JoinHorizontal(lipgloss.Top, leftCol, gap, clipped)
		return theme.VitalsFrameStyle().Render(joined)
	}

	stacked := lipgloss.JoinVertical(lipgloss.Center, hero, bottomCard, drawer)
	lines := strings.Split(stacked, "\n")
	heroLines := strings.Count(hero, "\n") + 1
	visH := heroLines + int(math.Round(float64(len(lines)-heroLines)*progress))
	if visH > len(lines) {
		visH = len(lines)
	}
	if visH < 1 {
		visH = 1
	}
	return theme.VitalsFrameStyle().Render(strings.Join(lines[:visH], "\n"))
}
