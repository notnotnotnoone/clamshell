package tui

import (
	"fmt"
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

func Wordmark(mode string) string {
	switch mode {
	case "coma":
		return strings.Join([]string{
			"▄▀▀ ▄▀▄ █▄ ▄█ ▄▀▄",
			"▀▄▄ ▀▄▀ █ ▀ █ █▀█",
		}, "\n")
	case "deep-coma":
		return strings.Join([]string{
			"█▀▄ █▀▀ █▀▀ █▀▄   ▄▀▀ ▄▀▄ █▄ ▄█ ▄▀▄",
			"█▄▀ █▄▄ █▄▄ █▀▀   ▀▄▄ ▀▄▀ █ ▀ █ █▀█",
		}, "\n")
	case "critical":
		return strings.Join([]string{
			"▄▀▀ █▀▄ █ ▀█▀ █ ▄▀▀ ▄▀▄ █  ",
			"▀▄▄ █▀▄ █  █  █ ▀▄▄ █▀█ █▄▄",
		}, "\n")
	default:
		return strings.Join([]string{
			"▄▀▀ █   ▄▀▄ █▄ ▄█ ▄▀▀ █▄█ █▀▀ █   █  ",
			"▀▄▄ █▄▄ █▀█ █ ▀ █ ▄██ █ █ █▄▄ █▄▄ █▄▄",
		}, "\n")
	}
}

func BatteryBar(pct int, width int) string {
	if width < 4 {
		width = 4
	}
	if pct < 0 {
		return "--%  " + strings.Repeat("░", width)
	}
	if pct > 100 {
		pct = 100
	}
	filled := (pct * width) / 100
	return fmt.Sprintf("%3d%%  %s%s", pct, strings.Repeat("▓", filled), strings.Repeat("░", width-filled))
}

var asciiRamp = []rune{'.', ':', '-', '=', '+', '*', '#', '%', '@'}

// RenderBackdrop generates a low-contrast full-viewport ASCII texture matching the theme.
func RenderBackdrop(theme Theme, width, height int) string {
	if width <= 0 || height <= 0 {
		return ""
	}
	style := lipgloss.NewStyle().Foreground(theme.Muted).Background(theme.Surface)
	lines := make([]string, height)
	for y := 0; y < height; y++ {
		var b strings.Builder
		b.Grow(width)
		for x := 0; x < width; x++ {
			b.WriteRune(backdropChar(theme.Backdrop, x, y, width, height))
		}
		lines[y] = style.Render(b.String())
	}
	return strings.Join(lines, "\n")
}

func backdropChar(kind BackdropKind, x, y, w, h int) rune {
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
	default: // BackdropGrain
		if (x*7+y*13)%11 == 0 {
			return '·'
		}
		if (x*5+y*17)%19 == 0 {
			return '.'
		}
		return ' '
	}
}

// CompositeCenter places foreground centered over a plain-canvas backdrop of size width x height.
// To keep ANSI escape sequences clean, rows containing the foreground replace only the centered band
// with plain background padding on the left and right of the foreground block.
func CompositeCenter(backdrop, foreground string, width, height int) string {
	if width <= 0 || height <= 0 {
		return foreground
	}
	bgLines := strings.Split(backdrop, "\n")
	for len(bgLines) < height {
		bgLines = append(bgLines, strings.Repeat(" ", width))
	}
	if len(bgLines) > height {
		bgLines = bgLines[:height]
	}

	fgLines := strings.Split(foreground, "\n")
	fgH := len(fgLines)
	fgW := 0
	for _, l := range fgLines {
		if w := lipgloss.Width(l); w > fgW {
			fgW = w
		}
	}

	startY := (height - fgH) / 2
	if startY < 0 {
		startY = 0
	}
	startX := (width - fgW) / 2
	if startX < 0 {
		startX = 0
	}

	out := make([]string, height)
	copy(out, bgLines)
	leftPad := strings.Repeat(" ", startX)
	for i, fl := range fgLines {
		row := startY + i
		if row < 0 || row >= height {
			continue
		}
		rightPadW := width - startX - lipgloss.Width(fl)
		if rightPadW < 0 {
			rightPadW = 0
		}
		out[row] = leftPad + fl + strings.Repeat(" ", rightPadW)
	}
	return strings.Join(out, "\n")
}
