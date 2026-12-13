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

// RenderGradientText applies a smooth horizontal gradient across each line of multi-line ASCII art
// while preserving the card's Surface background.
func RenderGradientText(art string, theme Theme) string {
	var c0, c1, c2 RGB
	switch theme.Mode {
	case "coma":
		c0, c1, c2 = RGB{0xF0, 0xF3, 0xF8}, RGB{0xC7, 0xCB, 0xD4}, RGB{0x8D, 0x96, 0xA4}
	case "deep-coma":
		c0, c1, c2 = RGB{0xF7, 0xE5, 0xC8}, RGB{0xD6, 0x94, 0x62}, RGB{0xA4, 0x56, 0x31}
	case "critical":
		c0, c1, c2 = RGB{0xF5, 0xE7, 0xEA}, RGB{0xC5, 0x78, 0x71}, RGB{0x9E, 0x34, 0x40}
	default: // Kyoto dusk
		c0, c1, c2 = RGB{0x9A, 0xB4, 0xD4}, RGB{0xF2, 0xE6, 0xD8}, RGB{0xE8, 0x9B, 0x60}
	}

	surf := parseHexRGB(string(theme.Surface))
	lines := strings.Split(art, "\n")
	out := make([]string, len(lines))
	for li, line := range lines {
		runes := []rune(line)
		n := len(runes)
		var b strings.Builder
		b.Grow(n * 28)
		for i, r := range runes {
			t := 0.0
			if n > 1 {
				t = float64(i) / float64(n-1)
			}
			var fg RGB
			if t < 0.5 {
				fg = LerpRGB(c0, c1, t*2)
			} else {
				fg = LerpRGB(c1, c2, (t-0.5)*2)
			}
			fmt.Fprintf(&b, "\x1b[38;2;%d;%d;%dm\x1b[48;2;%d;%d;%dm%c", fg.R, fg.G, fg.B, surf.R, surf.G, surf.B, r)
		}
		b.WriteString("\x1b[0m")
		out[li] = b.String()
	}
	return strings.Join(out, "\n")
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

// HeroLine represents a single line of the borderless floating hero rendered directly onto the gradient.
type HeroLine struct {
	Text string
	Kind string // "art", "wordmark", "battery", "pill", "badge", "err", "blank"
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

func renderFloatingLine(hl HeroLine, theme Theme, bg RGB) (string, int) {
	runes := []rune(hl.Text)
	n := len(runes)
	if n == 0 || hl.Kind == "blank" {
		return "", 0
	}

	lum := 0.299*float64(bg.R) + 0.587*float64(bg.G) + 0.114*float64(bg.B)
	var b strings.Builder
	b.Grow(n * 28)

	switch hl.Kind {
	case "wordmark":
		c0, c1, c2 := wordmarkPalette(theme.Mode)
		for i, r := range runes {
			t := 0.0
			if n > 1 {
				t = float64(i) / float64(n-1)
			}
			var fg RGB
			if t < 0.5 {
				fg = LerpRGB(c0, c1, t*2)
			} else {
				fg = LerpRGB(c1, c2, (t-0.5)*2)
			}
			if lum > 175 {
				fg = AdjustBrightness(fg, -40)
			}
			fmt.Fprintf(&b, "\x1b[38;2;%d;%d;%dm\x1b[48;2;%d;%d;%dm%c", fg.R, fg.G, fg.B, bg.R, bg.G, bg.B, r)
		}
		b.WriteString("\x1b[0m")
		return b.String(), n

	case "pill":
		pillBG := parseHexRGB(string(theme.Surface))
		pillFG := parseHexRGB(string(theme.Bright))
		txt := "  " + hl.Text + "  "
		fmt.Fprintf(&b, "\x1b[38;2;%d;%d;%dm\x1b[48;2;%d;%d;%dm%s\x1b[0m", pillFG.R, pillFG.G, pillFG.B, pillBG.R, pillBG.G, pillBG.B, txt)
		return b.String(), lipgloss.Width(txt)

	case "badge":
		badgeBG := parseHexRGB(string(theme.Danger))
		badgeFG := parseHexRGB(string(theme.Bright))
		txt := " " + hl.Text + " "
		fmt.Fprintf(&b, "\x1b[1m\x1b[38;2;%d;%d;%dm\x1b[48;2;%d;%d;%dm%s\x1b[0m", badgeFG.R, badgeFG.G, badgeFG.B, badgeBG.R, badgeBG.G, badgeBG.B, txt)
		return b.String(), lipgloss.Width(txt)

	case "err":
		errFG := parseHexRGB(string(theme.Danger))
		fmt.Fprintf(&b, "\x1b[1m\x1b[38;2;%d;%d;%dm\x1b[48;2;%d;%d;%dm%s\x1b[0m", errFG.R, errFG.G, errFG.B, bg.R, bg.G, bg.B, hl.Text)
		return b.String(), lipgloss.Width(hl.Text)

	default: // "art", "battery"
		fg := parseHexRGB(string(theme.Bright))
		if hl.Kind == "art" {
			fg = parseHexRGB(string(theme.Accent))
		}
		if lum > 175 {
			fg = RGB{0x22, 0x26, 0x2E}
		}
		fmt.Fprintf(&b, "\x1b[38;2;%d;%d;%dm\x1b[48;2;%d;%d;%dm%s\x1b[0m", fg.R, fg.G, fg.B, bg.R, bg.G, bg.B, hl.Text)
		return b.String(), lipgloss.Width(hl.Text)
	}
}

// frostedGlassBG blends the row's live vertical gradient with a subtle dark tint so the
// gradient flows smoothly right through the centered card like frosted glass (no flat black box).
func frostedGlassBG(rowBG RGB, theme Theme) RGB {
	tint := parseHexRGB(string(theme.Surface))
	return LerpRGB(rowBG, tint, 0.42)
}

func frostedBorderFG(rowBG RGB) RGB {
	lum := 0.299*float64(rowBG.R) + 0.587*float64(rowBG.G) + 0.114*float64(rowBG.B)
	if lum > 155 {
		return LerpRGB(rowBG, RGB{0xFF, 0xFF, 0xFF}, 0.42)
	}
	return LerpRGB(rowBG, RGB{0xFF, 0xFF, 0xFF}, 0.28)
}

// RenderFloatingHero renders the hero inside a frosted-glass rounded box whose interior and border
// continuously inherit each row's 5-stop vertical gradient (integrated with the gradient, no black box).
func RenderFloatingHero(theme Theme, ripple RippleState, lines []HeroLine, footer string, width, height int) string {
	if width <= 0 || height <= 0 {
		return ""
	}

	// Compute tight inner width from the widest hero line + 3 cols horizontal breathing room each side.
	maxLineW := 26
	for _, hl := range lines {
		w := lipgloss.Width(hl.Text)
		if hl.Kind == "pill" {
			w += 4
		} else if hl.Kind == "badge" {
			w += 2
		}
		if w > maxLineW {
			maxLineW = w
		}
	}
	innerW := maxLineW + 6
	boxW := innerW + 2 // left + right border
	if boxW > width-2 {
		boxW = width - 2
		innerW = boxW - 2
	}
	// Total box height: top border + top pad + len(lines) + bottom pad + bottom border
	boxH := len(lines) + 4

	startY := (height - boxH) / 2
	if footer != "" && height > boxH+6 {
		startY = (height-boxH)/2 - 1
	}
	if startY < 0 {
		startY = 0
	}
	startX := (width - boxW) / 2
	if startX < 0 {
		startX = 0
	}
	endX := startX + boxW
	if endX > width {
		endX = width
	}

	footerRow := height - 2
	if footerRow <= startY+boxH {
		footerRow = startY + boxH + 1
	}
	if footerRow >= height {
		footerRow = height - 1
	}

	out := make([]string, height)
	for y := 0; y < height; y++ {
		if y >= startY && y < startY+boxH {
			relY := y - startY
			rowBG := rowGradientBG(theme, ripple, y, height)
			glassBG := frostedGlassBG(rowBG, theme)
			bdrFG := frostedBorderFG(rowBG)

			var boxRow string
			switch {
			case relY == 0:
				boxRow = fmt.Sprintf("\x1b[38;2;%d;%d;%dm\x1b[48;2;%d;%d;%dm╭%s╮\x1b[0m",
					bdrFG.R, bdrFG.G, bdrFG.B, glassBG.R, glassBG.G, glassBG.B, strings.Repeat("─", innerW))
			case relY == boxH-1:
				boxRow = fmt.Sprintf("\x1b[38;2;%d;%d;%dm\x1b[48;2;%d;%d;%dm╰%s╯\x1b[0m",
					bdrFG.R, bdrFG.G, bdrFG.B, glassBG.R, glassBG.G, glassBG.B, strings.Repeat("─", innerW))
			case relY == 1 || relY == boxH-2:
				boxRow = fmt.Sprintf("\x1b[38;2;%d;%d;%dm\x1b[48;2;%d;%d;%dm│%s│\x1b[0m",
					bdrFG.R, bdrFG.G, bdrFG.B, glassBG.R, glassBG.G, glassBG.B, strings.Repeat(" ", innerW))
			default:
				hl := lines[relY-2]
				rendered, lineW := renderFloatingLine(hl, theme, glassBG)
				padL := (innerW - lineW) / 2
				if padL < 0 {
					padL = 0
				}
				padR := innerW - lineW - padL
				if padR < 0 {
					padR = 0
				}
				bdr := fmt.Sprintf("\x1b[38;2;%d;%d;%dm\x1b[48;2;%d;%d;%dm│\x1b[0m",
					bdrFG.R, bdrFG.G, bdrFG.B, glassBG.R, glassBG.G, glassBG.B)
				fillL := fmt.Sprintf("\x1b[48;2;%d;%d;%dm%s\x1b[0m", glassBG.R, glassBG.G, glassBG.B, strings.Repeat(" ", padL))
				fillR := fmt.Sprintf("\x1b[48;2;%d;%d;%dm%s\x1b[0m", glassBG.R, glassBG.G, glassBG.B, strings.Repeat(" ", padR))
				boxRow = bdr + fillL + rendered + fillR + bdr
			}

			left := renderBackdropSpan(theme, ripple, y, 0, startX, width, height)
			right := renderBackdropSpan(theme, ripple, y, endX, width, width, height)
			out[y] = left + boxRow + right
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
			bg := rowGradientBG(theme, ripple, y, height)
			lum := 0.299*float64(bg.R) + 0.587*float64(bg.G) + 0.114*float64(bg.B)
			var fg RGB
			if lum > 155 {
				fg = LerpRGB(bg, RGB{0x18, 0x1C, 0x22}, 0.26)
			} else {
				fg = LerpRGB(bg, RGB{0xFF, 0xFF, 0xFF}, 0.24)
			}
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

	// Place whisper footer low near the bottom edge so it stays out of the way.
	footerRow := height - 2
	if footerRow <= startY+fgH {
		footerRow = startY + fgH + 1
	}
	if footerRow >= height {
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
			// Blend footer almost into the row's gradient — barely visible until you look for it.
			lum := 0.299*float64(bg.R) + 0.587*float64(bg.G) + 0.114*float64(bg.B)
			var fg RGB
			if lum > 155 {
				fg = LerpRGB(bg, RGB{0x18, 0x1C, 0x22}, 0.26)
			} else {
				fg = LerpRGB(bg, RGB{0xFF, 0xFF, 0xFF}, 0.24)
			}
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
