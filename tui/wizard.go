package tui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

type WizardModel struct {
	backend  Backend
	step     int // 0=hotspot, 1=webhook, 2=prompts
	hsInput  textinput.Model
	whInput  textinput.Model
	profiles []string
	profIdx  int
	prompts  PromptsModel
	buzzMsg  string
	errMsg   string
}

func NewWizardModel(b Backend) WizardModel {
	cfg, _ := b.LoadSetupConfig()

	hs := textinput.New()
	hs.Placeholder = "Pixel_HS"
	hs.SetValue(cfg.HotspotName)
	hs.Focus()
	hs.CharLimit = 64
	hs.Width = 36

	wh := textinput.New()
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

func (w WizardModel) Update(msg tea.Msg) (WizardModel, tea.Cmd, bool) {
	k, isKey := msg.(tea.KeyMsg)

	switch w.step {
	case 0:
		if isKey {
			switch k.String() {
			case "esc":
				return w, nil, true
			case "down":
				if len(w.profiles) > 0 {
					w.profIdx = (w.profIdx + 1) % len(w.profiles)
					w.hsInput.SetValue(w.profiles[w.profIdx])
					return w, nil, false
				}
			case "up":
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
				if err := w.backend.TestDiscordBuzz(w.whInput.Value()); err != nil {
					w.buzzMsg = fmt.Sprintf("✕ %v", err)
				} else {
					w.buzzMsg = "✓ buzz sent"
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

	default: // step 2: prompts + save
		var cmd tea.Cmd
		var done bool
		w.prompts, cmd, done = w.prompts.Update(msg)
		if done {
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
		return w, cmd, false
	}
}

func (w WizardModel) View(theme Theme) string {
	title := lipgloss.NewStyle().Foreground(theme.Bright).Bold(true)
	dim := lipgloss.NewStyle().Foreground(theme.Muted)
	accent := lipgloss.NewStyle().Foreground(theme.Accent)
	errSt := lipgloss.NewStyle().Foreground(theme.Danger)

	var body strings.Builder
	var footer string

	switch w.step {
	case 0:
		body.WriteString(dim.Render("SETUP · 1/3") + "\n")
		body.WriteString(title.Render("HOTSPOT NAME") + "\n\n")
		body.WriteString(w.hsInput.View() + "\n")
		if len(w.profiles) > 0 {
			body.WriteString("\n" + dim.Render("Detected Wi-Fi (↑/↓ to pick):") + "\n")
			for i, p := range w.profiles {
				prefix := "  "
				if i == w.profIdx {
					prefix = "› "
				}
				body.WriteString(dim.Render(prefix+p) + "\n")
			}
		}
		if w.errMsg != "" {
			body.WriteString("\n" + errSt.Render(w.errMsg))
		}
		footer = "enter next · ↑/↓ pick wi-fi · esc cancel"

	case 1:
		body.WriteString(dim.Render("SETUP · 2/3") + "\n")
		body.WriteString(title.Render("DISCORD WEBHOOK (OPTIONAL)") + "\n\n")
		body.WriteString(w.whInput.View() + "\n")
		if v := strings.TrimSpace(w.whInput.Value()); v != "" {
			body.WriteString("\n" + dim.Render("Saved as: "+MaskWebhook(v)))
		}
		if w.buzzMsg != "" {
			body.WriteString("\n" + accent.Render(w.buzzMsg))
		}
		footer = "enter next · ctrl+b send test buzz · esc back"

	default:
		body.WriteString(dim.Render("SETUP · 3/3") + "\n")
		body.WriteString(title.Render("AGENT PROMPTS") + "\n\n")
		body.WriteString(w.prompts.View(theme, true))
		if w.errMsg != "" {
			body.WriteString("\n" + errSt.Render(w.errMsg))
		}
		footer = "enter install · a all · c copy · esc save & finish"
	}

	width := 48
	if w.step == 2 {
		width = 56
	}
	card := theme.CardStyle(width).Align(lipgloss.Left).Render(strings.TrimRight(body.String(), "\n"))
	return lipgloss.JoinVertical(lipgloss.Center, card, "", theme.FooterStyle().Render(footer))
}
