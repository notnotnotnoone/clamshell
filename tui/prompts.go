package tui

import (
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"clamshell/core/prompt"
)

const fallbackSnippet = prompt.Start + "\n" + prompt.Snippet + "\n" + prompt.End

type PromptsModel struct {
	backend   Backend
	items     []PromptItem
	loaded    bool
	busy      bool
	cursor    int
	statusMsg string
	inlineFix string
}

// promptsMsg is the result of any prompts action. Its items update the list by agent name.
type promptsMsg struct {
	items  []PromptItem
	list   bool // items is the full list
	status string
	fix    string
}

func NewPromptsModel(b Backend) PromptsModel {
	return PromptsModel{backend: b}
}

// Init loads the list.
func (m PromptsModel) Init() tea.Cmd {
	b := m.backend
	return func() tea.Msg { return promptsMsg{items: b.ListPrompts(), list: true} }
}

func (m *PromptsModel) apply(msg promptsMsg) {
	if msg.list {
		m.items, m.loaded = msg.items, true
		m.cursor = max(0, min(m.cursor, len(m.items)-1))
		return
	}
	m.busy, m.statusMsg, m.inlineFix = false, msg.status, msg.fix
	for _, it := range msg.items {
		for i := range m.items {
			if m.items[i].Agent == it.Agent {
				m.items[i] = it
			}
		}
	}
}

func (m PromptsModel) act(status string, do func(Backend) promptsMsg) (PromptsModel, tea.Cmd, bool) {
	b := m.backend
	m.busy, m.statusMsg, m.inlineFix = true, status, ""
	return m, func() tea.Msg { return do(b) }, false
}

func (m PromptsModel) Update(msg tea.Msg) (PromptsModel, tea.Cmd, bool) {
	if res, ok := msg.(promptsMsg); ok {
		m.apply(res)
		return m, nil, false
	}
	k, ok := msg.(tea.KeyMsg)
	if !ok {
		return m, nil, false
	}
	key := strings.ToLower(k.String())
	switch key {
	case "esc":
		return m, nil, true
	case "up", "k":
		m.cursor = max(0, m.cursor-1)
		return m, nil, false
	case "down", "j":
		m.cursor = max(0, min(m.cursor+1, len(m.items)-1))
		return m, nil, false
	}
	if m.busy || len(m.items) == 0 {
		return m, nil, false
	}

	sel, total := m.items[m.cursor], len(m.items)
	switch key {
	case "enter", " ":
		return m.act("Installing…", func(b Backend) promptsMsg {
			it, err := b.InstallPrompt(sel.Agent)
			if err == nil {
				done := "✓ installed "
				if sel.Outdated {
					done = "✓ updated "
				}
				return promptsMsg{items: []PromptItem{it}, status: done + sel.Agent}
			}
			it.Agent, it.Installed = sel.Agent, false
			if it.Path == "" {
				it.Path = sel.Path
			}
			if it.Err == "" {
				it.Err = err.Error()
			}
			return promptsMsg{items: []PromptItem{it}, status: fmt.Sprintf("✕ %s failed. Press c to Copy fix prompt.", sel.Agent)}
		})
	case "a":
		return m.act("Installing…", func(b Backend) promptsMsg {
			items, err := b.InstallAllPrompts()
			if err != nil {
				return promptsMsg{items: items, status: "✕ Some installs failed. Select one, then press c to Copy fix prompt."}
			}
			status := "✓ installed all agent prompts"
			if len(items) < total {
				status = fmt.Sprintf("✓ installed %d, skipped %d not used here", len(items), total-len(items))
			}
			return promptsMsg{items: items, status: status}
		})
	case "u":
		return m.act("Uninstalling…", func(b Backend) promptsMsg {
			it, err := b.UninstallPrompt(sel.Agent)
			if err != nil {
				return promptsMsg{status: strings.TrimSpace("✕ Uninstall failed. " + plainReason(err))}
			}
			return promptsMsg{items: []PromptItem{it}, status: "✓ uninstalled " + sel.Agent}
		})
	case "c":
		text, label := fallbackSnippet, "snippet"
		if sel.FixPrompt != "" {
			text, label = sel.FixPrompt, "fix prompt"
		}
		return m.act("Copying…", func(b Backend) promptsMsg {
			if err := b.CopyToClipboard(text); err != nil {
				return promptsMsg{status: "✕ clipboard unavailable. Copy this:", fix: text}
			}
			return promptsMsg{status: "✓ copied " + label}
		})
	}
	return m, nil, false
}

func (m PromptsModel) Footer() []string {
	return []string{"enter install", "a all", "u uninstall", "c copy", "esc back"}
}

// lines renders the list in at most rows lines, scrolled to keep the cursor visible.
func (m PromptsModel) lines(theme Theme, w, rows int) []string {
	on := func(c lipgloss.Color) lipgloss.Style {
		return lipgloss.NewStyle().Foreground(c).Background(theme.Surface)
	}
	if !m.loaded {
		return []string{on(theme.Muted).Render("Loading…")}
	}

	var tail []string
	if m.statusMsg != "" {
		if rows > 10 {
			tail = append(tail, "")
		}
		for _, l := range wrap(m.statusMsg, w, 2) {
			tail = append(tail, on(theme.Accent).Render(l))
		}
	}
	if m.inlineFix != "" {
		for _, l := range wrap(m.inlineFix, w, max(1, rows-len(tail)-3)) {
			tail = append(tail, on(theme.Muted).Render(l))
		}
	}

	var out []string
	start, end := window(len(m.items), m.cursor, max(1, rows-len(tail)))
	for i := start; i < end; i++ {
		it := m.items[i]
		mark, dot, style := "  ", "○", on(theme.Text)
		if it.Err != "" {
			dot, style = "✕", on(theme.Danger)
		} else if it.Installed {
			dot = "●"
		}
		if i == m.cursor {
			mark, style = "› ", on(theme.Bright).Bold(true)
		}
		name := fmt.Sprintf("%s%s %s ", mark, dot, pad(clean(it.Agent), 12))
		about := on(theme.Muted).Render(clean(it.Path))
		if it.Outdated && it.Err == "" {
			about = on(theme.Accent).Render("outdated, enter to update")
		}
		out = append(out, style.Render(name)+about)
	}
	return append(out, tail...)
}

func (m PromptsModel) View(theme Theme, maxW, maxH int) string {
	title := lipgloss.NewStyle().Foreground(theme.Bright).Background(theme.Surface).Bold(true)
	dim := lipgloss.NewStyle().Foreground(theme.Muted).Background(theme.Surface)
	head := []string{title.Render("AGENT PROMPTS")}
	if maxH >= CompactMinHeight {
		head = append(head, dim.Render("Tell your agents how to work in Coma"), "")
	}
	inner := max(4, min(56, maxW-2)-4)
	return card(theme, append(head, m.lines(theme, inner, maxH-4-len(head))...), 56, maxW, maxH)
}

// window picks which limit items of total to show so that cur stays in view.
func window(total, cur, limit int) (start, end int) {
	if total <= limit {
		return 0, total
	}
	start = max(0, min(cur-limit/2, total-limit))
	return start, start + limit
}
