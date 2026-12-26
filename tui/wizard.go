package tui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/bubbles/cursor"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

const maxVisibleWifi = 7

// WizardModel is the optional setup. Nothing in it is required.
type WizardModel struct {
	backend     Backend
	step        int // 0=hotspot, 1=webhook, 2=prompts
	hsInput     textinput.Model
	whInput     textinput.Model
	profiles    []string
	wifiLoading bool
	profIdx     int
	prompts     PromptsModel
	buzzing     bool
	buzzMsg     string
	buzzErr     bool
	errMsg      string
}

type wifiLoadedMsg []string
type buzzDoneMsg struct {
	webhook string
	err     error
}

func NewWizardModel(b Backend) WizardModel {
	cfg, _ := b.LoadSetupConfig()
	input := func(value string, limit int) textinput.Model {
		in := textinput.New()
		in.Prompt = "› "
		in.Placeholder = "none"
		in.CharLimit = limit
		in.Cursor.SetMode(cursor.CursorStatic)
		in.SetValue(value)
		return in
	}
	hs := input(cfg.HotspotName, 64)
	hs.Focus()
	wh := input(cfg.DiscordWebhook, 256)
	wh.EchoMode = textinput.EchoPassword

	return WizardModel{
		backend:     b,
		hsInput:     hs,
		whInput:     wh,
		wifiLoading: true,
		profIdx:     -1,
		prompts:     NewPromptsModel(b),
	}
}

// Init loads the slow parts (Wi-Fi scan, prompt files) in the background.
func (w WizardModel) Init() tea.Cmd {
	b := w.backend
	return tea.Batch(func() tea.Msg { return wifiLoadedMsg(b.ListWifiProfiles()) }, w.prompts.Init())
}

func (w WizardModel) save() (WizardModel, tea.Cmd, bool) {
	cfg := SetupConfig{
		HotspotName:    strings.TrimSpace(w.hsInput.Value()),
		DiscordWebhook: strings.TrimSpace(w.whInput.Value()),
	}
	if err := w.backend.SaveSetupConfig(cfg); err != nil {
		w.errMsg = strings.TrimSpace("Could not save. " + plainReason(err))
		return w, nil, false
	}
	return w, nil, true
}

func (w *WizardModel) goTo(step int) {
	w.step, w.errMsg = step, ""
	w.hsInput.Blur()
	w.whInput.Blur()
	switch step {
	case 0:
		w.hsInput.Focus()
	case 1:
		w.whInput.Focus()
	}
}

func (w WizardModel) Update(msg tea.Msg) (WizardModel, tea.Cmd, bool) {
	var cmd tea.Cmd
	switch msg := msg.(type) {
	case wifiLoadedMsg:
		w.profiles, w.wifiLoading, w.profIdx = msg, false, -1
		return w, nil, false
	case promptsMsg:
		w.prompts, cmd, _ = w.prompts.Update(msg)
		return w, cmd, false
	case buzzDoneMsg:
		w.buzzing = false
		if msg.webhook != strings.TrimSpace(w.whInput.Value()) {
			return w, nil, false // the address changed since, so the result no longer applies
		}
		w.buzzMsg, w.buzzErr = "✓ buzz sent", msg.err != nil
		if msg.err != nil {
			reason := strings.ReplaceAll(plainReason(msg.err), msg.webhook, MaskWebhook(msg.webhook))
			w.buzzMsg = strings.TrimSpace("✕ Not sent. " + reason)
		}
		return w, nil, false
	}

	k := ""
	if msg, ok := msg.(tea.KeyMsg); ok {
		k = msg.String()
	}
	if k == "ctrl+s" {
		return w.save()
	}

	switch w.step {
	case 0:
		switch k {
		case "esc":
			return w, nil, true
		case "enter":
			w.goTo(1)
			return w, nil, false
		case "down", "tab", "up", "shift+tab":
			if n := len(w.profiles); n > 0 {
				if k == "down" || k == "tab" {
					w.profIdx = (w.profIdx + 1) % n
				} else if w.profIdx--; w.profIdx < 0 {
					w.profIdx = n - 1
				}
				w.hsInput.SetValue(w.profiles[w.profIdx])
				w.hsInput.CursorEnd()
			}
			return w, nil, false
		}
		w.hsInput, cmd = w.hsInput.Update(msg)

	case 1:
		switch k {
		case "esc":
			w.goTo(0)
			return w, nil, false
		case "enter":
			w.goTo(2)
			return w, nil, false
		case "ctrl+b":
			hook := strings.TrimSpace(w.whInput.Value())
			if w.buzzing || hook == "" {
				return w, nil, false
			}
			b := w.backend
			w.buzzing, w.buzzMsg, w.buzzErr = true, "Sending…", false
			return w, func() tea.Msg { return buzzDoneMsg{hook, b.TestDiscordBuzz(hook)} }, false
		}
		before := w.whInput.Value()
		w.whInput, cmd = w.whInput.Update(msg)
		if w.whInput.Value() != before {
			w.buzzMsg = ""
		}

	default:
		switch strings.ToLower(k) {
		case "s":
			return w.save()
		case "esc":
			w.goTo(1)
			return w, nil, false
		}
		w.prompts, cmd, _ = w.prompts.Update(msg)
	}
	return w, cmd, false
}

func (w WizardModel) Footer() []string {
	switch w.step {
	case 0:
		return []string{"enter next", "↑/↓ pick wi-fi", "ctrl+s save", "esc close"}
	case 1:
		return []string{"enter next", "ctrl+b test buzz", "ctrl+s save", "esc back"}
	}
	return []string{"s save and close", "enter install", "a all", "c copy", "esc back"}
}

func (w WizardModel) View(theme Theme, maxW, maxH int) string {
	on := func(c lipgloss.Color) lipgloss.Style {
		return lipgloss.NewStyle().Foreground(c).Background(theme.Surface)
	}
	title, dim, danger := on(theme.Bright).Bold(true), on(theme.Muted), on(theme.Danger)
	want := 48
	if w.step == 2 {
		want = 56
	}
	inner := max(4, min(want, maxW-2)-4)
	roomy := maxH >= CompactMinHeight
	var out []string
	add := func(style lipgloss.Style, s string, most int) {
		for _, l := range wrap(s, inner, most) {
			out = append(out, style.Render(l))
		}
	}
	head := func(step, name, help string) {
		add(dim, step, 1)
		add(title, name, 1)
		if w.errMsg != "" {
			add(danger, w.errMsg, 3)
		} else if roomy && help != "" {
			add(dim, help, 2)
		}
		if roomy {
			out = append(out, "")
		}
	}
	field := func(in textinput.Model) {
		in.Width = max(1, inner-4)
		in.PromptStyle, in.TextStyle, in.PlaceholderStyle = on(theme.Accent), on(theme.Bright), dim
		in.Cursor.Style, in.Cursor.TextStyle = on(theme.Accent), on(theme.Bright)
		out = append(out, in.View(), on(theme.Border).Render(strings.Repeat("─", inner)))
	}

	switch w.step {
	case 0:
		head("SETUP · 1/3", "HOTSPOT (OPTIONAL)", "The phone hotspot you use on the go. Leave it empty if you have none.")
		field(w.hsInput)
		if w.wifiLoading {
			add(dim, "Looking for saved Wi-Fi…", 1)
			break
		}
		rows := maxH - 3 - len(out) // border and the "more" line
		if roomy {
			rows -= 2
		}
		start, end := window(len(w.profiles), w.profIdx, max(0, min(maxVisibleWifi, rows)))
		for i := start; i < end; i++ {
			mark, style := "  ", dim
			if i == w.profIdx {
				mark, style = "› ", title
			}
			out = append(out, style.Render(clip(mark+clean(w.profiles[i]), inner)))
		}
		if end < len(w.profiles) {
			add(dim, fmt.Sprintf("  … +%d more", len(w.profiles)-end), 1)
		}

	case 1:
		head("SETUP · 2/3", "DISCORD WEBHOOK (OPTIONAL)", "Get alerts in a Discord channel. Leave it empty to skip.")
		field(w.whInput)
		if v := strings.TrimSpace(w.whInput.Value()); v != "" {
			add(dim, "Shown as "+MaskWebhook(v), 2)
		}
		if w.buzzMsg != "" {
			style := on(theme.Accent)
			if w.buzzErr {
				style = danger
			}
			add(style, w.buzzMsg, 3)
		}

	default:
		head("SETUP · 3/3", "AGENT PROMPTS (OPTIONAL)", "")
		out = append(out, w.prompts.lines(theme, inner, maxH-4-len(out))...)
	}
	return card(theme, out, want, maxW, maxH)
}
