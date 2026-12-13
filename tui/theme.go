package tui

import (
	"fmt"

	"github.com/charmbracelet/lipgloss"
)

type BackdropKind string

const (
	BackdropDigits    BackdropKind = "digits"
	BackdropASCIIRamp BackdropKind = "ascii-ramp"
	BackdropDiamonds  BackdropKind = "diamonds"
	BackdropScanlines BackdropKind = "scanlines"
)

type RGB struct {
	R, G, B uint8
}

func (c RGB) Hex() string {
	return fmt.Sprintf("#%02X%02X%02X", c.R, c.G, c.B)
}

func LerpRGB(a, b RGB, t float64) RGB {
	if t <= 0 {
		return a
	}
	if t >= 1 {
		return b
	}
	return RGB{
		R: uint8(float64(a.R) + (float64(b.R)-float64(a.R))*t + 0.5),
		G: uint8(float64(a.G) + (float64(b.G)-float64(a.G))*t + 0.5),
		B: uint8(float64(a.B) + (float64(b.B)-float64(a.B))*t + 0.5),
	}
}

func AdjustBrightness(c RGB, delta float64) RGB {
	clamp := func(v float64) uint8 {
		if v < 0 {
			return 0
		}
		if v > 255 {
			return 255
		}
		return uint8(v + 0.5)
	}
	return RGB{
		R: clamp(float64(c.R) + delta),
		G: clamp(float64(c.G) + delta),
		B: clamp(float64(c.B) + delta),
	}
}

type Theme struct {
	Name     string
	Mode     string
	Backdrop BackdropKind
	Stops    [5]RGB
	Surface  lipgloss.Color
	Muted    lipgloss.Color
	Border   lipgloss.Color
	Accent   lipgloss.Color
	Text     lipgloss.Color
	Bright   lipgloss.Color
	Danger   lipgloss.Color
}

// GradientAt returns the smoothly interpolated 5-stop vertical gradient color at t in [0, 1].
func (t Theme) GradientAt(pos float64) RGB {
	if pos <= 0 {
		return t.Stops[0]
	}
	if pos >= 1 {
		return t.Stops[4]
	}
	scaled := pos * 4.0
	idx := int(scaled)
	if idx >= 4 {
		return t.Stops[4]
	}
	return LerpRGB(t.Stops[idx], t.Stops[idx+1], scaled-float64(idx))
}

func ThemeForMode(mode string) Theme {
	switch mode {
	case "coma":
		// Snow country (13/20) — lunar gray shutdown with ASCII ramp
		return Theme{
			Name:     "Snow country",
			Mode:     "coma",
			Backdrop: BackdropASCIIRamp,
			Stops: [5]RGB{
				{0xD5, 0xDA, 0xDF}, // 0%   #D5DADF
				{0xC7, 0xCB, 0xD4}, // 25%  #C7CBD4
				{0x9B, 0xA2, 0xAC}, // 50%  #9BA2AC
				{0x59, 0x60, 0x6B}, // 75%  #59606B
				{0x25, 0x2A, 0x32}, // 100% #252A32
			},
			Surface: lipgloss.Color("#1E232B"),
			Muted:   lipgloss.Color("#7A8390"),
			Border:  lipgloss.Color("#6B7482"),
			Accent:  lipgloss.Color("#B4BCC8"),
			Text:    lipgloss.Color("#D2D6DE"),
			Bright:  lipgloss.Color("#ECEFF4"),
			Danger:  lipgloss.Color("#C57871"),
		}
	case "deep-coma":
		// Autumn ridge (16/20) — diamond dots
		return Theme{
			Name:     "Autumn ridge",
			Mode:     "deep-coma",
			Backdrop: BackdropDiamonds,
			Stops: [5]RGB{
				{0x24, 0x18, 0x0F}, // 0%   #24180F
				{0x59, 0x2E, 0x1C}, // 25%  #592E1C
				{0xA4, 0x56, 0x31}, // 50%  #A45631
				{0xC8, 0x80, 0x50}, // 75%  #C88050
				{0xEA, 0xCB, 0x9D}, // 100% #EACB9D
			},
			Surface: lipgloss.Color("#1B120C"),
			Muted:   lipgloss.Color("#8B644A"),
			Border:  lipgloss.Color("#7A4226"),
			Accent:  lipgloss.Color("#C88050"),
			Text:    lipgloss.Color("#EACB9D"),
			Bright:  lipgloss.Color("#F7E5C8"),
			Danger:  lipgloss.Color("#D96B52"),
		}
	case "critical":
		// Shrine gate (19/20) — CRT scanlines
		return Theme{
			Name:     "Shrine gate",
			Mode:     "critical",
			Backdrop: BackdropScanlines,
			Stops: [5]RGB{
				{0x10, 0x12, 0x1E}, // 0%   #10121E
				{0x2D, 0x1B, 0x27}, // 25%  #2D1B27
				{0x7C, 0x29, 0x32}, // 50%  #7C2932
				{0xC5, 0x78, 0x71}, // 75%  #C57871
				{0xE2, 0xC9, 0xCE}, // 100% #E2C9CE
			},
			Surface: lipgloss.Color("#110E18"),
			Muted:   lipgloss.Color("#8F676E"),
			Border:  lipgloss.Color("#7C2932"),
			Accent:  lipgloss.Color("#C57871"),
			Text:    lipgloss.Color("#E2C9CE"),
			Bright:  lipgloss.Color("#F5E7EA"),
			Danger:  lipgloss.Color("#E05A5A"),
		}
	default:
		// Kyoto dusk (04/20) — semi-energetic standby with digits texture
		return Theme{
			Name:     "Kyoto dusk",
			Mode:     "normal",
			Backdrop: BackdropDigits,
			Stops: [5]RGB{
				{0x0A, 0x16, 0x2B}, // 0%   #0A162B
				{0x1E, 0x3D, 0x6E}, // 25%  #1E3D6E
				{0x82, 0x94, 0xA8}, // 50%  #8294A8
				{0xE8, 0xAE, 0x7E}, // 75%  #E8AE7E
				{0xD5, 0x6D, 0x37}, // 100% #D56D37
			},
			Surface: lipgloss.Color("#0F1B33"),
			Muted:   lipgloss.Color("#8B9BB2"),
			Border:  lipgloss.Color("#4C668C"),
			Accent:  lipgloss.Color("#E8AE7E"),
			Text:    lipgloss.Color("#DDE4EE"),
			Bright:  lipgloss.Color("#F5EDE4"),
			Danger:  lipgloss.Color("#D56D37"),
		}
	}
}

func (t Theme) CardStyle(width int) lipgloss.Style {
	return lipgloss.NewStyle().
		Width(width).
		Background(t.Surface).
		Foreground(t.Text).
		Border(lipgloss.RoundedBorder()).
		BorderForeground(t.Border).
		BorderBackground(t.Surface).
		Padding(1, 2).
		Align(lipgloss.Center)
}

func (t Theme) DrawerStyle(width, height int) lipgloss.Style {
	s := lipgloss.NewStyle().
		Width(width).
		Background(t.Surface).
		Foreground(t.Text).
		Border(lipgloss.RoundedBorder()).
		BorderForeground(t.Border).
		BorderBackground(t.Surface).
		Padding(1, 2)
	if height > 0 {
		s = s.Height(height)
	}
	return s
}

func (t Theme) PillStyle(primary bool) lipgloss.Style {
	if primary {
		return lipgloss.NewStyle().
			Foreground(t.Bright).
			Background(t.Border).
			Padding(0, 2)
	}
	return lipgloss.NewStyle().
		Foreground(t.Accent).
		Background(t.Surface).
		Padding(0, 1)
}

// FooterStyle renders thin, faint, wide-spaced muted gray hints.
func (t Theme) FooterStyle() lipgloss.Style {
	return lipgloss.NewStyle().
		Foreground(t.Muted).
		Faint(true).
		Align(lipgloss.Center)
}

func (t Theme) BadgeStyle() lipgloss.Style {
	return lipgloss.NewStyle().
		Foreground(t.Bright).
		Background(t.Danger).
		Padding(0, 1).
		Bold(true)
}

// VitalsFrameStyle renders the outer theme-matched outline framing the expanded Vitals dashboard.
func (t Theme) VitalsFrameStyle() lipgloss.Style {
	return lipgloss.NewStyle().
		Background(t.Surface).
		Border(lipgloss.RoundedBorder()).
		BorderForeground(t.Border).
		BorderBackground(t.Surface).
		Padding(0, 1)
}
