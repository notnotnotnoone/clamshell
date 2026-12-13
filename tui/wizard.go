package tui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

const maxVisibleWifi = 7

type WizardModel struct {
	backend  Backend
	step     int // 0=hotspot, 1=webhook, 2=prompts
	hsInput  textinput.Model
	whInput  textinput.Model
	profiles []string
	profIdx  int
	prompts  PromptsModel
	buzzMsg  string
	buzzErr  bool
	errMsg   string
}

func NewWizardModel(b Backend) WizardModel {
	cfg, _ := b.LoadSetupConfig()

	hs := textinput.New()
	hs.Prompt = "› "
	hs.Placeholder = "Pixel_HS"
	hs.SetValue(cfg.HotspotName)
	hs.Focus()
	hs.CharLimit = 64
	hs.Width = 36

	wh := textinput.New()
	wh.Prompt = "› "
	wh.Placeholder = "https://discord.com/api/webhooks/..."
	wh.SetValue(cfg.DiscordWebhook)
	wh.EchoMode = textinput.EchoPassword
	wh.CharLimit = 256
	wh.Width = 36

	return WizardModel{
		backend:  b,
		step:     0,
		hsInput:  hs,
		whInput:  wh,
		profiles: b.ListWifiProfiles(),
		profIdx:  -1,
		prompts:  NewPromptsModel(b),
	}
}

func (w WizardModel) saveAndFinish() (WizardModel, tea.Cmd, bool) {
	cfg := SetupConfig{
		HotspotName:    strings.TrimSpace(w.hsInput.Value()),
		DiscordWebhook: strings.TrimSpace(w.whInput.Value()),
	}
	if err := w.backend.SaveSetupConfig(cfg); err != nil {
		w.errMsg = fmt.Sprintf("save failed: %v", err)
		return w, nil, false
	}
	return w, nil, true
}

func (w WizardModel) Update(msg tea.Msg) (WizardModel, tea.Cmd, bool) {
	k, isKey := msg.(tea.KeyMsg)

	switch w.step {
	case 0:
		if isKey {
			switch k.String() {
			case "esc":
				return w, nil, true
			case "down", "tab":
				if len(w.profiles) > 0 {
					w.profIdx = (w.profIdx + 1) % len(w.profiles)
					w.hsInput.SetValue(w.profiles[w.profIdx])
					return w, nil, false
				}
			case "up", "shift+tab":
				if len(w.profiles) > 0 {
					if w.profIdx <= 0 {
						w.profIdx = len(w.profiles) - 1
					} else {
						w.profIdx--
					}
					w.hsInput.SetValue(w.profiles[w.profIdx])
					return w, nil, false
				}
			case "enter":
				if strings.TrimSpace(w.hsInput.Value()) == "" {
					w.errMsg = "hotspot name is required"
					return w, nil, false
				}
				w.errMsg = ""
				w.step = 1
				w.hsInput.Blur()
				w.whInput.Focus()
				return w, nil, false
			}
		}
		var cmd tea.Cmd
		w.hsInput, cmd = w.hsInput.Update(msg)
		return w, cmd, false

	case 1:
		if isKey {
			switch k.String() {
			case "esc":
				w.step = 0
				w.whInput.Blur()
				w.hsInput.Focus()
				return w, nil, false
			case "ctrl+b":
				if err := w.backend.TestDiscordBuzz(strings.TrimSpace(w.whInput.Value())); err != nil {
					w.buzzMsg = fmt.Sprintf("✕ %v", err)
					w.buzzErr = true
				} else {
					w.buzzMsg = "✓ buzz sent"
					w.buzzErr = false
				}
				return w, nil, false
			case "enter":
				w.errMsg = ""
				w.step = 2
				w.whInput.Blur()
				w.prompts.Refresh()
				return w, nil, false
			}
		}
		var cmd tea.Cmd
		w.whInput, cmd = w.whInput.Update(msg)
		return w, cmd, false

	default: // step 2: prompts + explicit skip
		if isKey && k.String() == "s" {
			return w.saveAndFinish()
		}
		var cmd tea.Cmd
		var done bool
		w.prompts, cmd, done = w.prompts.Update(msg)
		if done {
			return w.saveAndFinish()
		}
		return w, cmd, false
	}
}

func (w WizardModel) FooterText() string {
	switch w.step {
	case 0:
		if len(w.profiles) > 0 {
			return "↑/↓ cycle wi-fi"
		}
		return ""
	case 1:
		return "ctrl+b test buzz"
	default:
		return "a all     c copy     s skip"
	}
}

func (w WizardModel) ViewCard(theme Theme) string {
	title := lipgloss.NewStyle().Foreground(theme.Bright).Background(theme.Surface).Bold(true)
	dim := lipgloss.NewStyle().Foreground(theme.Muted).Background(theme.Surface)
	accent := lipgloss.NewStyle().Foreground(theme.Accent).Background(theme.Surface)
	sel := lipgloss.NewStyle().Foreground(theme.Bright).Background(theme.Surface).Bold(true)
	errSt := lipgloss.NewStyle().Foreground(theme.Danger).Background(theme.Surface)
	rule := lipgloss.NewStyle().Foreground(theme.Border).Background(theme.Surface).Render(strings.Repeat("─", 40))

	// Harmonize textinput colors directly with the active gradient theme.
	styleInput := func(in textinput.Model) textinput.Model {
		in.PromptStyle = lipgloss.NewStyle().Foreground(theme.Accent).Background(theme.Surface)
		in.TextStyle = lipgloss.NewStyle().Foreground(theme.Bright).Background(theme.Surface)
		in.PlaceholderStyle = lipgloss.NewStyle().Foreground(theme.Muted).Background(theme.Surface)
		in.Cursor.Style = lipgloss.NewStyle().Foreground(theme.Accent)
		return in
	}
	hsView := styleInput(w.hsInput).View()
	whView := styleInput(w.whInput).View()

	var body strings.Builder

	switch w.step {
	case 0:
		body.WriteString(dim.Render("SETUP · 1/3") + "\n")
		body.WriteString(title.Render("HOTSPOT NAME") + "\n\n")
		body.WriteString(hsView + "\n")
		body.WriteString(rule + "\n")
		if len(w.profiles) > 0 {
			counter := fmt.Sprintf("Wi-Fi (%d)", len(w.profiles))
			if w.profIdx >= 0 {
				counter = fmt.Sprintf("Wi-Fi (%d/%d)", w.profIdx+1, len(w.profiles))
			}
			body.WriteString("\n" + dim.Render(counter) + "\n")
			start, end := wifiWindow(len(w.profiles), w.profIdx, maxVisibleWifi)
			for i := start; i < end; i++ {
				if i == w.profIdx {
					body.WriteString(sel.Render("› "+w.profiles[i]) + "\n")
				} else {
					body.WriteString(dim.Render("  "+w.profiles[i]) + "\n")
				}
			}
			if end < len(w.profiles) {
				body.WriteString(dim.Render(fmt.Sprintf("  … +%d more", len(w.profiles)-end)) + "\n")
			}
		}
		if w.errMsg != "" {
			body.WriteString("\n" + errSt.Render(w.errMsg))
		}

	case 1:
		body.WriteString(dim.Render("SETUP · 2/3") + "\n")
		body.WriteString(title.Render("DISCORD WEBHOOK (OPTIONAL)") + "\n\n")
		body.WriteString(whView + "\n")
		body.WriteString(rule + "\n")
		if v := strings.TrimSpace(w.whInput.Value()); v != "" {
			body.WriteString("\n" + dim.Render("Saved as: "+MaskWebhook(v)))
		}
		if w.buzzMsg != "" {
			st := accent
			if w.buzzErr {
				st = errSt
			}
			body.WriteString("\n" + st.Render(w.buzzMsg))
		}

	default:
		body.WriteString(dim.Render("SETUP · 3/3") + "\n")
		body.WriteString(title.Render("AGENT PROMPTS") + "\n\n")
		body.WriteString(w.prompts.ViewCard(theme, true))
		body.WriteString("\n" + theme.PillStyle(false).Render("s · skip & finish"))
		if w.errMsg != "" {
			body.WriteString("\n" + errSt.Render(w.errMsg))
		}
	}

	width := 48
	if w.step == 2 {
		width = 56
	}
	return theme.CardStyle(width).Align(lipgloss.Left).Render(strings.TrimRight(body.String(), "\n"))
}

func (w WizardModel) View(theme Theme) string {
	return w.ViewCard(theme)
}

func wifiWindow(total, cur, limit int) (int, int) {
	if total <= limit {
		return 0, total
	}
	if cur < 0 {
		return 0, limit
	}
	start := cur - limit/2
	if start < 0 {
		start = 0
	}
	if start+limit > total {
		start = total - limit
	}
	return start, start + limit
}
