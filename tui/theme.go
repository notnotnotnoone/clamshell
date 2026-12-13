package tui

import "github.com/charmbracelet/lipgloss"

type BackdropKind string

const (
	BackdropGrain     BackdropKind = "grain"
	BackdropASCIIRamp BackdropKind = "ascii-ramp"
	BackdropDiamonds  BackdropKind = "diamonds"
	BackdropScanlines BackdropKind = "scanlines"
)

type Theme struct {
	Name     string
	Mode     string
	Backdrop BackdropKind
	Surface  lipgloss.Color
	Muted    lipgloss.Color
	Border   lipgloss.Color
	Accent   lipgloss.Color
	Text     lipgloss.Color
	Bright   lipgloss.Color
	Danger   lipgloss.Color
}

func ThemeForMode(mode string) Theme {
	switch mode {
	case "coma":
		return Theme{
			Name:     "Snow country",
			Mode:     "coma",
			Backdrop: BackdropASCIIRamp,
			Surface:  lipgloss.Color("#252A32"),
			Muted:    lipgloss.Color("#59606B"),
			Border:   lipgloss.Color("#59606B"),
			Accent:   lipgloss.Color("#9BA2AC"),
			Text:     lipgloss.Color("#C7CBD4"),
			Bright:   lipgloss.Color("#E8EAEE"),
			Danger:   lipgloss.Color("#C57871"),
		}
	case "deep-coma":
		return Theme{
			Name:     "Autumn ridge",
			Mode:     "deep-coma",
			Backdrop: BackdropDiamonds,
			Surface:  lipgloss.Color("#24180F"),
			Muted:    lipgloss.Color("#592E1C"),
			Border:   lipgloss.Color("#A45631"),
			Accent:   lipgloss.Color("#C88050"),
			Text:     lipgloss.Color("#EACB9D"),
			Bright:   lipgloss.Color("#F5DFBA"),
			Danger:   lipgloss.Color("#C57871"),
		}
	case "critical":
		return Theme{
			Name:     "Shrine gate",
			Mode:     "critical",
			Backdrop: BackdropScanlines,
			Surface:  lipgloss.Color("#10121E"),
			Muted:    lipgloss.Color("#2D1B27"),
			Border:   lipgloss.Color("#7C2932"),
			Accent:   lipgloss.Color("#C57871"),
			Text:     lipgloss.Color("#E2C9CE"),
			Bright:   lipgloss.Color("#F4E6E8"),
			Danger:   lipgloss.Color("#E05A5A"),
		}
	default:
		return Theme{
			Name:     "Moon haze",
			Mode:     "normal",
			Backdrop: BackdropGrain,
			Surface:  lipgloss.Color("#23262E"),
			Muted:    lipgloss.Color("#747B8B"),
			Border:   lipgloss.Color("#343A40"),
			Accent:   lipgloss.Color("#A19D99"),
			Text:     lipgloss.Color("#D4CEC3"),
			Bright:   lipgloss.Color("#E2D8C7"),
			Danger:   lipgloss.Color("#C57871"),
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
			Background(t.Muted).
			Padding(0, 2).
			Bold(true)
	}
	return lipgloss.NewStyle().
		Foreground(t.Accent).
		Background(t.Surface).
		Padding(0, 1)
}

func (t Theme) FooterStyle() lipgloss.Style {
	return lipgloss.NewStyle().
		Foreground(t.Muted).
		Align(lipgloss.Center)
}

func (t Theme) BadgeStyle() lipgloss.Style {
	return lipgloss.NewStyle().
		Foreground(t.Bright).
		Background(t.Danger).
		Padding(0, 1).
		Bold(true)
}
