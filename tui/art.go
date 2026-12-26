package tui

import (
	"fmt"
	"math"
	"strings"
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

// Wordmark returns a compact, sharp 3-line ASCII wordmark that fits tightly inside the centered card.
func Wordmark(mode string) string {
	switch mode {
	case "coma":
		return strings.Join([]string{
			"▄███▄ ▄███▄ █▄ ▄█ ▄███▄",
			"██ ▀▀ ██ ██ █ ▀ █ ██▄██",
			"▀███▀ ▀███▀ █   █ ██ ██",
		}, "\n")
	case "deep-coma":
		return strings.Join([]string{
			"███▄ ████ ████ ███▄  ▄███ ▄██▄ █▄ ▄█ ▄██▄",
			"██ █ ██▄▄ ██▄▄ ██▄█  ██   ██ █ █ ▀ █ ██▄█",
			"███▀ ██▄▄ ██▄▄ ██    ▀███ ▀██▀ █   █ ██ █",
		}, "\n")
	case "critical":
		return strings.Join([]string{
			"▄███ ███▄ ██ ████ ██ ▄███ ▄██▄ ██  ",
			"██   ██▄▀ ██  ██  ██ ██   ██▄█ ██  ",
			"▀███ ██ █ ██  ██  ██ ▀███ ██ █ ████",
		}, "\n")
	default:
		return strings.Join([]string{
			"▄███ ██   ▄██▄ █▄ ▄█ ▄███ ██ █ ████ ██   ██  ",
			"██   ██   ██▄█ █ ▀ █ ▀██▄ ████ ██▄▄ ██   ██  ",
			"▀███ ████ ██ █ █   █ ███▀ ██ █ ██▄▄ ████ ████",
		}, "\n")
	}
}

func parseHexRGB(hex string) RGB {
	s := strings.TrimPrefix(strings.TrimSpace(hex), "#")
	if len(s) != 6 {
		return RGB{0x18, 0x1C, 0x22}
	}
	var r, g, b uint8
	_, _ = fmt.Sscanf(s, "%02x%02x%02x", &r, &g, &b)
	return RGB{r, g, b}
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

// BatteryBarWithLife renders BatteryBar with remaining battery time beside it when known.
func BatteryBarWithLife(pct int, width int, life string) string {
	bar := BatteryBar(pct, width)
	l := strings.TrimSpace(life)
	if l == "" || l == "—" {
		return bar
	}
	return fmt.Sprintf("%s   %s", bar, l)
}

var asciiRamp = []rune{'@', '%', '#', '*', '+', '=', '-', ':', '.'}
var digitGlyphs = []rune{'0', '1', '2', '3', '4', '5', '6', '7', '8', '9'}
var waveGlyphs = []rune{'░', '▒', '▓', '▒', '░'}

func backdropChar(kind BackdropKind, x, y, h int) rune {
	switch kind {
	case BackdropNone:
		return ' '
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
	if kind == BackdropScanlines {
		return AdjustBrightness(bg, -16.0)
	}
	// Always keep backdrop glyphs softly visible across the entire vertical gradient
	// (never crossing zero contrast in the middle): blend smoothly toward bright mist
	// so letters stay crisp on dark, mid, and light stops alike.
	lum := 0.299*float64(bg.R) + 0.587*float64(bg.G) + 0.114*float64(bg.B)
	strength := 0.14 + 0.18*smoothstep(140.0, 225.0, lum)
	return LerpRGB(bg, RGB{0xFF, 0xFF, 0xFF}, strength)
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

func rowGradientBG(theme Theme, ripple RippleState, y, height int) RGB {
	pos := 0.0
	if height > 1 {
		pos = float64(y) / float64(height-1)
	}
	if !ripple.Active {
		return theme.GradientAt(pos)
	}
	if ripple.RadiusNorm <= 0 {
		return AdjustBrightness(ripple.FromTheme.GradientAt(pos), ripple.Pulse*28.0)
	}
	if ripple.RadiusNorm > 0.35 {
		return ripple.ToTheme.GradientAt(pos)
	}
	return ripple.FromTheme.GradientAt(pos)
}

func wordmarkPalette(mode string) (RGB, RGB, RGB) {
	switch mode {
	case "coma":
		return RGB{0xF4, 0xF7, 0xFB}, RGB{0xD2, 0xD7, 0xE0}, RGB{0x9B, 0xA4, 0xB2}
	case "deep-coma":
		return RGB{0xFA, 0xEC, 0xD6}, RGB{0xDF, 0x9C, 0x68}, RGB{0xB2, 0x5E, 0x35}
	case "critical":
		return RGB{0xFA, 0xEE, 0xF0}, RGB{0xD6, 0x84, 0x7C}, RGB{0xB0, 0x3A, 0x48}
	default: // Kyoto dusk
		return RGB{0xC8, 0xDC, 0xF4}, RGB{0xF8, 0xF1, 0xE8}, RGB{0xF0, 0xA6, 0x6B}
	}
}
