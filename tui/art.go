package tui

import (
	"fmt"
	"math"
	"strings"

	"github.com/charmbracelet/lipgloss"
)

var breathGlyphs = []string{"  z  ", " zZ  ", " zZz "}

// ClamshellFrame returns a 3-line ASCII laptop illustration.
// frame: 0=open, 1=closing1, 2=closing2, 3=shut.
func ClamshellFrame(frame int, breathPhase int, sleeping bool) string {
	if frame < 0 {
		frame = 0
	}
	if frame > 3 {
		frame = 3
	}
	if breathPhase < 0 {
		breathPhase = 0
	}
	zzz := "     "
	if sleeping && frame == 3 {
		zzz = breathGlyphs[breathPhase%len(breathGlyphs)]
	}
	switch frame {
	case 0:
		return strings.Join([]string{
			"  ╭─────────╮  ",
			"  │  > _    │  ",
			" ╭┴─────────┴╮ ",
		}, "\n")
	case 1:
		return strings.Join([]string{
			"   ╭───────╮   ",
			"  ╭┴───────┴╮  ",
			"  ╰─────────╯  ",
		}, "\n")
	case 2:
		return strings.Join([]string{
			"               ",
			"  ╭─────────╮  ",
			"  ╰═════════╯  ",
		}, "\n")
	default:
		return strings.Join([]string{
			"          " + zzz,
			"  ╭─────────╮  ",
			"  │ ═══════ │  ",
		}, "\n")
	}
}

// Wordmark returns a sleek, architectural thin-line ASCII wordmark for the current mode.
func Wordmark(mode string) string {
	switch mode {
	case "coma":
		return strings.Join([]string{
			"┌─┐ ┌─┐ ┌┬┐ ┌─┐",
			"│   │ │ │││ ├─┤",
			"└─┘ └─┘ ┴ ┴ ┴ ┴",
		}, "\n")
	case "deep-coma":
		return strings.Join([]string{
			"┌┬┐ ┌─┐ ┌─┐ ┌─┐   ┌─┐ ┌─┐ ┌┬┐ ┌─┐",
			" ││ ├┤  ├┤  ├─┘   │   │ │ │││ ├─┤",
			"─┴┘ └─┘ └─┘ ┴     └─┘ └─┘ ┴ ┴ ┴ ┴",
		}, "\n")
	case "critical":
		return strings.Join([]string{
			"┌─┐ ┬─┐ ┬ ┌┬┐ ┬ ┌─┐ ┌─┐ ┬  ",
			"│   ├┬┘ │  │  │ │   ├─┤ │  ",
			"└─┘ ┴└─ ┴  ┴  ┴ └─┘ ┴ ┴ ┴─┘",
		}, "\n")
	default:
		return strings.Join([]string{
			"┌─┐ ┬   ┌─┐ ┌┬┐ ┌─┐ ┬ ┬ ┌─┐ ┬   ┬  ",
			"│   │   ├─┤ │││ └─┐ ├─┤ ├┤  │   │  ",
			"└─┘ ┴─┘ ┴ ┴ ┴ ┴ └─┘ ┴ ┴ └─┘ ┴─┘ ┴─┘",
		}, "\n")
	}
}

func BatteryBar(pct int, width int) string {
	if width < 4 {
		width = 4
	}
	if pct < 0 {
		return "--%   " + strings.Repeat("─", width)
	}
	if pct > 100 {
		pct = 100
	}
	filled := (pct * width) / 100
	return fmt.Sprintf("%d%%   %s%s", pct, strings.Repeat("━", filled), strings.Repeat("─", width-filled))
}

var asciiRamp = []rune{'@', '%', '#', '*', '+', '=', '-', ':', '.'}
var digitGlyphs = []rune{'0', '1', '2', '3', '4', '5', '6', '7', '8', '9'}
var waveGlyphs = []rune{'░', '▒', '▓', '▒', '░'}

func backdropChar(kind BackdropKind, x, y, h int) rune {
	switch kind {
	case BackdropASCIIRamp:
		if (x+y)%2 == 1 {
			return ' '
		}
		idx := 0
		if h > 1 {
			idx = (y * (len(asciiRamp) - 1)) / (h - 1)
		}
		return asciiRamp[idx]
	case BackdropDiamonds:
		if y%2 == 0 && x%4 == 0 {
			return '·'
		}
		if y%2 == 1 && x%4 == 2 {
			return '◇'
		}
		return ' '
	case BackdropScanlines:
		if y%2 == 0 {
			return '─'
		}
		return ' '
	default: // BackdropDigits (Kyoto dusk)
		if x%2 == 1 {
			return ' '
		}
		return digitGlyphs[(x*7+y*13+x*y)%len(digitGlyphs)]
	}
}

func smoothstep(edge0, edge1, x float64) float64 {
	if x <= edge0 {
		return 0
	}
	if x >= edge1 {
		return 1
	}
	t := (x - edge0) / (edge1 - edge0)
	return t * t * (3 - 2*t)
}

func fgForBg(bg RGB, kind BackdropKind) RGB {
	lum := 0.299*float64(bg.R) + 0.587*float64(bg.G) + 0.114*float64(bg.B)
	if kind == BackdropScanlines {
		return AdjustBrightness(bg, -16.0)
	}
	// Smoothly cross-fade from subtle lighter glyphs on dark stops to subtle darker glyphs on bright stops,
	// eliminating any hard luminance step across the gradient.
	t := smoothstep(90.0, 195.0, lum)
	delta := 18.0*(1.0-t) - 18.0*t
	return AdjustBrightness(bg, delta)
}

func writeCellANSI(b *strings.Builder, fg, bg RGB, ch rune) {
	fmt.Fprintf(b, "\x1b[38;2;%d;%d;%dm\x1b[48;2;%d;%d;%dm%c", fg.R, fg.G, fg.B, bg.R, bg.G, bg.B, ch)
}

// renderBackdropSpan renders columns [xStart, xEnd) of row y with true 5-stop RGB gradient,
// mode texture, and optional 2-pulse + radial ripple wave.
func renderBackdropSpan(theme Theme, ripple RippleState, y, xStart, xEnd, width, height int) string {
	if xEnd <= xStart || width <= 0 || height <= 0 {
		return ""
	}
	pos := 0.0
	if height > 1 {
		pos = float64(y) / float64(height-1)
	}

	var b strings.Builder
	b.Grow((xEnd - xStart) * 32)

	// Fast path when no ripple is active: one bg/fg ANSI pair per span!
	if !ripple.Active {
		bg := theme.GradientAt(pos)
		fg := fgForBg(bg, theme.Backdrop)
		fmt.Fprintf(&b, "\x1b[38;2;%d;%d;%dm\x1b[48;2;%d;%d;%dm", fg.R, fg.G, fg.B, bg.R, bg.G, bg.B)
		for x := xStart; x < xEnd; x++ {
			b.WriteRune(backdropChar(theme.Backdrop, x, y, height))
		}
		b.WriteString("\x1b[0m")
		return b.String()
	}

	// Pulse phase (before radial expansion): uniform 2-pulse brightness wave on fromTheme.
	if ripple.RadiusNorm <= 0 {
		bg := AdjustBrightness(ripple.FromTheme.GradientAt(pos), ripple.Pulse*28.0)
		fg := fgForBg(bg, ripple.FromTheme.Backdrop)
		fmt.Fprintf(&b, "\x1b[38;2;%d;%d;%dm\x1b[48;2;%d;%d;%dm", fg.R, fg.G, fg.B, bg.R, bg.G, bg.B)
		for x := xStart; x < xEnd; x++ {
			b.WriteRune(backdropChar(ripple.FromTheme.Backdrop, x, y, height))
		}
		b.WriteString("\x1b[0m")
		return b.String()
	}

	// Radial ripple expansion phase: circular wavefront sweeps from screen center outward.
	cx := float64(width) * 0.5
	cy := float64(height) * 0.5
	maxR := math.Hypot(cx*0.5, cy)
	radius := ripple.RadiusNorm * maxR
	const band = 2.4

	fromBG := ripple.FromTheme.GradientAt(pos)
	fromFG := fgForBg(fromBG, ripple.FromTheme.Backdrop)
	toBG := ripple.ToTheme.GradientAt(pos)
	toFG := fgForBg(toBG, ripple.ToTheme.Backdrop)

	for x := xStart; x < xEnd; x++ {
		dx := (float64(x) - cx) * 0.5
		dy := float64(y) - cy
		dist := math.Hypot(dx, dy)
		diff := dist - radius

		switch {
		case diff < -band:
			writeCellANSI(&b, toFG, toBG, backdropChar(ripple.ToTheme.Backdrop, x, y, height))
		case diff > band:
			writeCellANSI(&b, fromFG, fromBG, backdropChar(ripple.FromTheme.Backdrop, x, y, height))
		default:
			// Wavefront shimmer ring
			norm := (diff + band) / (2 * band) // [0, 1]
			ringBG := LerpRGB(toBG, fromBG, norm)
			ringBG = AdjustBrightness(ringBG, 32.0*(1.0-math.Abs(norm*2-1)))
			ringFG := AdjustBrightness(ringBG, 65.0)
			gi := int(norm * float64(len(waveGlyphs)-1))
			if gi < 0 {
				gi = 0
			}
			if gi >= len(waveGlyphs) {
				gi = len(waveGlyphs) - 1
			}
			writeCellANSI(&b, ringFG, ringBG, waveGlyphs[gi])
		}
	}
	b.WriteString("\x1b[0m")
	return b.String()
}

// RenderBackdrop generates the full-viewport 5-stop vertical gradient with ASCII texture.
func RenderBackdrop(theme Theme, width, height int) string {
	if width <= 0 || height <= 0 {
		return ""
	}
	lines := make([]string, height)
	for y := 0; y < height; y++ {
		lines[y] = renderBackdropSpan(theme, RippleState{}, y, 0, width, width, height)
	}
	return strings.Join(lines, "\n")
}

// RenderScene composites the centered foreground block AND an optional lower whisper footer
// directly over the full-screen 5-stop gradient backdrop with zero blank horizontal strips.
func RenderScene(theme Theme, ripple RippleState, foreground string, footer string, width, height int) string {
	if width <= 0 || height <= 0 {
		return foreground
	}

	fgLines := strings.Split(foreground, "\n")
	fgH := len(fgLines)
	fgW := 0
	for _, l := range fgLines {
		if w := lipgloss.Width(l); w > fgW {
			fgW = w
		}
	}

	// Shift card slightly above vertical center when footer is present so footer sits lower cleanly.
	startY := (height - fgH) / 2
	if footer != "" && height > fgH+6 {
		startY = (height-fgH)/2 - 1
	}
	if startY < 0 {
		startY = 0
	}
	startX := (width - fgW) / 2
	if startX < 0 {
		startX = 0
	}

	footerRow := startY + fgH + 2
	if footerRow >= height-1 {
		footerRow = height - 1
	}

	out := make([]string, height)
	for y := 0; y < height; y++ {
		if y >= startY && y < startY+fgH {
			fl := fgLines[y-startY]
			lineW := lipgloss.Width(fl)
			// Center narrower lines within fgW while keeping gradient on both outer sides.
			lineStart := startX + (fgW-lineW)/2
			if lineStart < 0 {
				lineStart = 0
			}
			lineEnd := lineStart + lineW
			if lineEnd > width {
				lineEnd = width
			}
			left := renderBackdropSpan(theme, ripple, y, 0, lineStart, width, height)
			right := renderBackdropSpan(theme, ripple, y, lineEnd, width, width, height)
			out[y] = left + fl + "\x1b[0m" + right
			continue
		}

		if footer != "" && y == footerRow {
			fw := lipgloss.Width(footer)
			fStart := (width - fw) / 2
			if fStart < 0 {
				fStart = 0
			}
			fEnd := fStart + fw
			if fEnd > width {
				fEnd = width
			}
			// Render footer text with the row's exact gradient background so it floats seamlessly!
			pos := 0.0
			if height > 1 {
				pos = float64(y) / float64(height-1)
			}
			bg := theme.GradientAt(pos)
			if ripple.Active {
				if ripple.RadiusNorm > 0.5 {
					bg = ripple.ToTheme.GradientAt(pos)
				} else {
					bg = ripple.FromTheme.GradientAt(pos)
				}
			}
			lum := 0.299*float64(bg.R) + 0.587*float64(bg.G) + 0.114*float64(bg.B)
			t := smoothstep(115.0, 185.0, lum)
			fg := LerpRGB(RGB{0xD6, 0xDC, 0xE6}, RGB{0x2C, 0x32, 0x3C}, t)
			styledFooter := fmt.Sprintf("\x1b[2m\x1b[38;2;%d;%d;%dm\x1b[48;2;%d;%d;%dm%s\x1b[0m",
				fg.R, fg.G, fg.B, bg.R, bg.G, bg.B, footer)

			left := renderBackdropSpan(theme, ripple, y, 0, fStart, width, height)
			right := renderBackdropSpan(theme, ripple, y, fEnd, width, width, height)
			out[y] = left + styledFooter + right
			continue
		}

		out[y] = renderBackdropSpan(theme, ripple, y, 0, width, width, height)
	}
	return strings.Join(out, "\n")
}

// CompositeCenter preserves backwards compatibility for tests by compositing foreground over the gradient.
func CompositeCenter(backdrop, foreground string, width, height int) string {
	return RenderScene(ThemeForMode("coma"), RippleState{}, foreground, "", width, height)
}
