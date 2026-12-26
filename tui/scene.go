package tui

import (
	"fmt"
	"math"
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

// HeroLine is one centered line drawn directly on the gradient.
type HeroLine struct {
	Text string
	Kind string // "art", "wordmark", "battery", "lead", "pill", "note", "proc", "err", "raw", "blank"
}

const (
	heroTextW  = 45 // widest wordmark
	heroInnerW = heroTextW + 6
)

func sgr(fg, bg RGB) string {
	return fmt.Sprintf("\x1b[38;2;%d;%d;%dm\x1b[48;2;%d;%d;%dm", fg.R, fg.G, fg.B, bg.R, bg.G, bg.B)
}

// renderHeroLine paints one line on bg and returns it with its width, never more than maxW cells.
func renderHeroLine(hl HeroLine, theme Theme, bg RGB, maxW int) (string, int) {
	if hl.Text == "" || hl.Kind == "blank" || maxW <= 0 {
		return "", 0
	}
	hex := func(c lipgloss.Color) RGB { return parseHexRGB(string(c)) }

	switch hl.Kind {
	case "raw": // already styled
		return paintRowWithBG(hl.Text, maxW, bg, readable(hex(theme.Text), bg, 4.5)), maxW

	case "wordmark":
		runes := []rune(ansi.Truncate(hl.Text, maxW, ""))
		c0, c1, c2 := wordmarkPalette(theme.Mode)
		var b strings.Builder
		for i, r := range runes {
			t := 0.0
			if len(runes) > 1 {
				t = float64(i) / float64(len(runes)-1)
			}
			fg := LerpRGB(c0, c1, t*2)
			if t >= 0.5 {
				fg = LerpRGB(c1, c2, (t-0.5)*2)
			}
			b.WriteString(sgr(readable(fg, bg, 3), bg))
			b.WriteRune(r)
		}
		b.WriteString("\x1b[0m")
		return b.String(), len(runes)

	case "pill":
		txt := "  " + clip(hl.Text, maxW-4) + "  "
		if theme.Plain {
			txt = "[ " + clip(hl.Text, maxW-4) + " ]"
		}
		txt = ansi.Truncate(txt, maxW, "")
		return sgr(hex(theme.Bright), hex(theme.Surface)) + txt + "\x1b[0m", lipgloss.Width(txt)

	case "proc":
		txt := clip(hl.Text, maxW)
		name := sgr(readable(hex(theme.Text), bg, 4.5), bg)
		on := sgr(readable(hex(theme.Accent), bg, 3), bg) + "●" + name
		off := sgr(readable(hex(theme.Muted), bg, 3), bg) + "○" + name
		return name + strings.NewReplacer("●", on, "○", off).Replace(txt) + "\x1b[0m", lipgloss.Width(txt)
	}

	txt, attr, fg, least := clip(hl.Text, maxW), "", hex(theme.Text), 4.5
	switch hl.Kind {
	case "art":
		fg, least = hex(theme.Accent), 3
	case "battery":
		fg = hex(theme.Bright)
	case "lead":
		fg, attr = hex(theme.Bright), "\x1b[1m"
	case "err":
		fg, attr = hex(theme.Danger), "\x1b[1m"
	}
	return attr + sgr(readable(fg, bg, least), bg) + txt + "\x1b[0m", lipgloss.Width(txt)
}

// centered renders a hero line in a cell of exactly width columns.
func centered(hl HeroLine, width int, theme Theme, bg RGB) string {
	s, w := renderHeroLine(hl, theme, bg, width)
	left := (width - w) / 2
	fill := fmt.Sprintf("\x1b[48;2;%d;%d;%dm", bg.R, bg.G, bg.B)
	return fill + strings.Repeat(" ", left) + s + fill + strings.Repeat(" ", width-w-left) + "\x1b[0m"
}

// paintRowWithBG fits a styled line to width and keeps bg behind it across inner resets.
func paintRowWithBG(s string, width int, bg, defaultFG RGB) string {
	if width <= 0 {
		return ""
	}
	if lipgloss.Width(s) > width {
		s = ansi.Truncate(s, width, "")
	}
	base := sgr(defaultFG, bg)
	fill := strings.Repeat(" ", max(0, width-lipgloss.Width(s)))
	return base + strings.ReplaceAll(s, "\x1b[0m", "\x1b[0m"+base) + fill + "\x1b[0m"
}

// frostedGlassBG lets the gradient show through a card.
func frostedGlassBG(rowBG RGB, theme Theme, tint float64) RGB {
	return LerpRGB(rowBG, parseHexRGB(string(theme.Surface)), tint)
}

func frostedBorderFG(rowBG RGB) RGB {
	strength := 0.28
	if 0.299*float64(rowBG.R)+0.587*float64(rowBG.G)+0.114*float64(rowBG.B) > 155 {
		strength = 0.42
	}
	return LerpRGB(rowBG, RGB{0xFF, 0xFF, 0xFF}, strength)
}

// scene draws content rows centered over the gradient, plus the footer.
// row returns a painted line and its width for content row i.
func scene(theme Theme, ripple RippleState, contentW, contentH int, row func(i int, rowBG RGB) string, footer string, width, height int) string {
	if width <= 0 || height <= 0 {
		return ""
	}
	footerRow := height - 2
	if contentH > height-3 {
		footerRow = height - 1
	}
	startY := (height - contentH) / 2
	if height > contentH+6 {
		startY--
	}
	startY = max(0, min(startY, footerRow-contentH))
	contentW = min(contentW, width)
	startX := (width - contentW) / 2

	out := make([]string, height)
	for y := range out {
		x0, x1, mid := width, width, ""
		if i := y - startY; footer != "" && y == footerRow {
			bg := rowGradientBG(theme, ripple, y, height)
			txt := ansi.Truncate(" "+footer+" ", width, "") // keeps the texture off the words
			w := lipgloss.Width(txt)
			x0 = (width - w) / 2
			x1 = x0 + w
			mid = sgr(readable(LerpRGB(bg, RGB{0xFF, 0xFF, 0xFF}, 0.3), bg, 4.5), bg) + txt + "\x1b[0m"
		} else if i >= 0 && i < contentH {
			x0, x1 = startX, startX+contentW
			mid = row(i, rowGradientBG(theme, ripple, y, height))
		}
		out[y] = renderBackdropSpan(theme, ripple, y, 0, x0, width, height) + mid +
			renderBackdropSpan(theme, ripple, y, x1, width, width, height)
	}
	return strings.Join(out, "\n")
}

// glassBox draws rows inside a rounded frosted card whose fill follows the gradient.
func glassBox(theme Theme, ripple RippleState, innerW, rows int, tint float64, row func(i int, bg RGB) string, footer string, width, height int) string {
	return scene(theme, ripple, innerW+2, rows+4, func(i int, rowBG RGB) string {
		bg := frostedGlassBG(rowBG, theme, tint)
		edge := sgr(frostedBorderFG(rowBG), bg)
		switch i {
		case 0:
			return edge + "╭" + strings.Repeat("─", innerW) + "╮\x1b[0m"
		case rows + 3:
			return edge + "╰" + strings.Repeat("─", innerW) + "╯\x1b[0m"
		case 1, rows + 2:
			return edge + "│" + strings.Repeat(" ", innerW) + "│\x1b[0m"
		}
		return edge + "│" + row(i-2, bg) + edge + "│\x1b[0m"
	}, footer, width, height)
}

// RenderHero draws the hero card.
func RenderHero(theme Theme, ripple RippleState, lines []HeroLine, footer string, width, height int) string {
	return glassBox(theme, ripple, heroInnerW, len(lines), 0.42, func(i int, bg RGB) string {
		return centered(lines[i], heroInnerW, theme, bg)
	}, footer, width, height)
}

// RenderPlain draws lines straight on the gradient with no card. Coma and tiny terminals use it.
func RenderPlain(theme Theme, ripple RippleState, lines []HeroLine, footer string, width, height int) string {
	if width <= 0 || height <= 0 {
		return ""
	}
	out := strings.Split(scene(theme, ripple, 0, 0, nil, footer, width, height), "\n")
	startY := max(0, (height-1-len(lines))/2)
	for i, hl := range lines {
		y := startY + i
		if hl.Text == "" || hl.Kind == "blank" || y >= height-1 {
			continue
		}
		bg := rowGradientBG(theme, ripple, y, height)
		if hl.Kind != "art" && hl.Kind != "raw" {
			// A little clear space keeps the texture off the words.
			s, w := renderHeroLine(hl, theme, bg, width-4)
			cell := paintRowWithBG("  "+s, w+4, bg, bg)
			x := (width - w - 4) / 2
			out[y] = renderBackdropSpan(theme, ripple, y, 0, x, width, height) + cell + renderBackdropSpan(theme, ripple, y, x+w+4, width, width, height)
			continue
		}
		s, w := renderHeroLine(hl, theme, bg, width)
		x := (width - w) / 2
		out[y] = renderBackdropSpan(theme, ripple, y, 0, x, width, height) + s + renderBackdropSpan(theme, ripple, y, x+w, width, width, height)
	}
	return strings.Join(out, "\n")
}

// RenderCard draws an opaque card (setup, prompts) over the gradient.
func RenderCard(theme Theme, ripple RippleState, card, footer string, width, height int) string {
	lines := strings.Split(card, "\n")
	w := min(lipgloss.Width(card), width)
	return scene(theme, ripple, w, min(len(lines), height-1), func(i int, _ RGB) string {
		return ansi.Truncate(lines[i], w, "") + "\x1b[0m"
	}, footer, width, height)
}

// card frames lines in at most maxW x maxH cells, giving up padding before content.
func card(theme Theme, lines []string, want, maxW, maxH int) string {
	width := max(8, min(want, maxW-2))
	padY := 1
	if len(lines)+4 > maxH {
		padY = 0
	}
	lines = lines[:max(0, min(len(lines), maxH-2-2*padY))]
	fit := make([]string, len(lines))
	for i, l := range lines {
		fit[i] = clip(l, width-4)
	}
	return lipgloss.NewStyle().
		Width(width).
		Background(theme.Surface).
		Foreground(theme.Text).
		Border(lipgloss.RoundedBorder()).
		BorderForeground(theme.Border).
		BorderBackground(theme.Surface).
		Padding(padY, 2).
		Render(strings.Join(fit, "\n"))
}

// vitalsLayout is where the open drawer puts things. Scrolling and drawing must agree on it.
type vitalsLayout struct {
	hero            []HeroLine
	leftW, rightW   int
	bodyH, contentH int
	split           bool
}

// RenderVitals grows the hero card into the full vitals panel as progress goes from 0 to 1.
func RenderVitals(theme Theme, ripple RippleState, l vitalsLayout, bottom, body []string, progress float64, footer string, width, height int) string {
	fullW := l.leftW + 4
	if l.split {
		fullW = 2 + l.leftW + 3 + l.rightW + 2
	}
	grow := func(from, to int) int { return from + int(math.Round(float64(to-from)*progress)) }
	innerW := min(grow(heroInnerW, fullW), width-2)
	rows := min(grow(len(l.hero), l.contentH), height-5)
	divider := parseHexRGB(string(theme.Border))

	return glassBox(theme, ripple, innerW, rows, 0.66, func(i int, bg RGB) string {
		fg := readable(parseHexRGB(string(theme.Text)), bg, 4.5)
		line := func(from []string, i, w int) string {
			if i < 0 || i >= len(from) {
				return paintRowWithBG("", w, bg, fg)
			}
			return paintRowWithBG(from[i], w, bg, fg)
		}
		left := func(w int) string {
			if i < len(l.hero) {
				return centered(l.hero[i], w, theme, bg)
			}
			return line(bottom, i-len(l.hero)-1, w)
		}
		gap := paintRowWithBG("", 2, bg, fg)

		if l.split {
			rightW := innerW - l.leftW - 7
			if rightW <= 0 {
				return left(innerW)
			}
			return gap + left(l.leftW) + sgr(divider, bg) + " │ \x1b[0m" + line(body, i, rightW) + gap
		}
		w := innerW - 4
		at := i - len(l.hero) - 1 - len(bottom) - 1
		switch {
		case at < 0:
			return gap + left(w) + gap
		case at == 0:
			return gap + sgr(divider, bg) + strings.Repeat("─", w) + "\x1b[0m" + gap
		}
		return gap + line(body, at-1, w) + gap
	}, footer, width, height)
}
