package tui

import (
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

const fallbackSnippet = "<!-- coma:start -->\nRunning lid-shut in Coma. Check coma status at end of each task. If coma: keep working heads-down, save often, queue questions, close browsers right after use. If deep-coma: text-only, 1 quick snap max then close, no dev servers, queue everything. Never wait for user in coma.\n<!-- coma:end -->"

type PromptsModel struct {
	backend   Backend
	items     []PromptItem
	cursor    int
	statusMsg string
	inlineFix string
}

func NewPromptsModel(b Backend) PromptsModel {
	m := PromptsModel{backend: b}
	m.Refresh()
	return m
}

func (m *PromptsModel) Refresh() {
	if m.backend == nil {
		return
	}
	m.items = m.backend.ListPrompts()
	if len(m.items) == 0 {
		m.cursor = 0
		return
	}
	if m.cursor >= len(m.items) {
		m.cursor = len(m.items) - 1
	}
}

func (m PromptsModel) Update(msg tea.Msg) (PromptsModel, tea.Cmd, bool) {
	k, ok := msg.(tea.KeyMsg)
	if !ok {
		return m, nil, false
	}
	switch k.String() {
	case "esc":
		return m, nil, true
	case "up", "k":
		if m.cursor > 0 {
			m.cursor--
		}
	case "down", "j":
		if m.cursor < len(m.items)-1 {
			m.cursor++
		}
	case "enter", " ":
		if m.cursor >= 0 && m.cursor < len(m.items) {
			it, err := m.backend.InstallPrompt(m.items[m.cursor].Agent)
			m.items[m.cursor] = it
			if err != nil {
				m.statusMsg = fmt.Sprintf("✕ %s failed — press c to Copy fix prompt", it.Agent)
			} else {
				m.statusMsg = fmt.Sprintf("✓ installed %s", it.Agent)
				m.inlineFix = ""
			}
		}
	case "a":
		items, err := m.backend.InstallAllPrompts()
		m.items = items
		if err != nil {
			m.statusMsg = fmt.Sprintf("some installs failed — select + c to Copy fix prompt")
		} else {
			m.statusMsg = "✓ installed all file-based agent prompts"
			m.inlineFix = ""
		}
	case "u":
		if m.cursor >= 0 && m.cursor < len(m.items) {
			it, err := m.backend.UninstallPrompt(m.items[m.cursor].Agent)
			if err != nil {
				m.statusMsg = fmt.Sprintf("✕ uninstall failed: %v", err)
			} else {
				m.items[m.cursor] = it
				m.statusMsg = fmt.Sprintf("✓ uninstalled %s", it.Agent)
			}
		}
	case "c":
		text := fallbackSnippet
		label := "snippet"
		if m.cursor >= 0 && m.cursor < len(m.items) && m.items[m.cursor].FixPrompt != "" {
			text = m.items[m.cursor].FixPrompt
			label = "fix prompt"
		}
		if err := m.backend.CopyToClipboard(text); err != nil {
			m.statusMsg = fmt.Sprintf("clipboard unavailable (%v) — copy below:", err)
			m.inlineFix = text
		} else {
			m.statusMsg = fmt.Sprintf("✓ copied %s to clipboard", label)
			m.inlineFix = ""
		}
	}
	return m, nil, false
}

func (m PromptsModel) FooterText() string {
	return "a all     u uninstall     c copy"
}

func (m PromptsModel) ViewCard(theme Theme, embedded bool) string {
	title := lipgloss.NewStyle().Foreground(theme.Bright).Background(theme.Surface).Bold(true)
	dim := lipgloss.NewStyle().Foreground(theme.Muted).Background(theme.Surface)
	sel := lipgloss.NewStyle().Foreground(theme.Bright).Background(theme.Surface).Bold(true)
	norm := lipgloss.NewStyle().Foreground(theme.Text).Background(theme.Surface)
	errSt := lipgloss.NewStyle().Foreground(theme.Danger).Background(theme.Surface)

	var b strings.Builder
	if !embedded {
		b.WriteString(title.Render("AGENT PROMPTS") + "\n")
		b.WriteString(dim.Render("Coma Check instructions") + "\n\n")
	}

	for i, it := range m.items {
		cursor := "  "
		if i == m.cursor {
			cursor = "› "
		}
		dot := "○"
		if it.Err != "" {
			dot = "✕"
		} else if it.Installed {
			dot = "●"
		}
		line := fmt.Sprintf("%s%s %-12s %s", cursor, dot, it.Agent, dim.Render(it.Path))
		if i == m.cursor {
			b.WriteString(sel.Render(line) + "\n")
		} else if it.Err != "" {
			b.WriteString(errSt.Render(line) + "\n")
		} else {
			b.WriteString(norm.Render(line) + "\n")
		}
	}

	if m.statusMsg != "" {
		b.WriteString("\n" + lipgloss.NewStyle().Foreground(theme.Accent).Background(theme.Surface).Render(m.statusMsg) + "\n")
	}
	if m.inlineFix != "" {
		b.WriteString(dim.Render(m.inlineFix) + "\n")
	}

	if embedded {
		return b.String()
	}
	return theme.CardStyle(56).Align(lipgloss.Left).Render(strings.TrimRight(b.String(), "\n"))
}

func (m PromptsModel) View(theme Theme, embedded bool) string {
	return m.ViewCard(theme, embedded)
}
