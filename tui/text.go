package tui

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

// clean makes outside text (network names, process names, errors) safe to draw on one line.
func clean(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return ' '
		}
		if unicode.IsControl(r) || r == utf8.RuneError {
			return -1
		}
		return r
	}, ansi.Strip(s))
	return strings.Join(strings.Fields(s), " ")
}

// clip shortens s to w cells. Wide characters count as two.
func clip(s string, w int) string {
	if w <= 0 {
		return ""
	}
	if lipgloss.Width(s) <= w {
		return s
	}
	return ansi.Truncate(s, w, "…")
}

// pad clips or fills s to exactly w cells.
func pad(s string, w int) string {
	s = clip(s, w)
	return s + strings.Repeat(" ", max(0, w-lipgloss.Width(s)))
}

// wrap breaks s into at most maxLines lines of w cells.
func wrap(s string, w, maxLines int) []string {
	lines := strings.Split(ansi.Wrap(s, max(1, w), ""), "\n")
	if len(lines) > maxLines {
		lines = lines[:maxLines]
		lines[maxLines-1] = ansi.Truncate(strings.TrimRight(lines[maxLines-1], " "), max(1, w-1), "") + "…"
	}
	return lines
}

var errNoise = regexp.MustCompile(`(?i)fork/exec|syscall|exit status|errno|0x[0-9a-f]+|[a-z]:\\|\.dll|^(open|read|write|rename|remove|createfile|post|get) `)

// winPath also takes the word that leads to the path. Only folder names, and a file name that
// ends in an extension, may contain spaces.
var winPath = regexp.MustCompile(`(?i)(?:[,;]? \b(?:see|in|at|to|from|of|for))? *(?:"(?:[a-z]:\\|\\\\)[^"]*"|(?:[a-z]:\\|\\\\)(?:[^\\:"]+\\)*(?:[^\\:"]*?\.\w+|[^\s\\:",]*))`)

var toolPrefix = regexp.MustCompile(`^(coma|thaw|enter|powercfg|netsh|reg|discord): `)

// plainReason turns an error into one short sentence, or "" when it holds nothing a person can use.
func plainReason(err error) string {
	if err == nil {
		return ""
	}
	s := toolPrefix.ReplaceAllString(clean(err.Error()), "")
	low := strings.ToLower(s)
	for _, known := range []struct{ match, say string }{
		{"access is denied", "Windows denied access."},
		{"permission denied", "Windows denied access."},
		{"no such host", "There is no internet connection."},
		{"network is unreachable", "There is no internet connection."},
		{"deadline exceeded", "It took too long."},
		{"timed out", "It took too long."},
		{"timeout", "It took too long."},
	} {
		if strings.Contains(low, known.match) {
			return known.say
		}
	}
	if errNoise.MatchString(s) {
		// Go wraps errors as "what: where: cause", so the last readable part is the cause.
		parts := strings.Split(s, ": ")
		s = ""
		for i := len(parts) - 1; i >= 0 && s == ""; i-- {
			if part := strings.Trim(winPath.ReplaceAllString(parts[i], ""), " ,;"); !errNoise.MatchString(part) {
				s = part
			}
		}
	}
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	r, n := utf8.DecodeRuneInString(s)
	s = string(unicode.ToUpper(r)) + s[n:]
	if !strings.ContainsAny(s[len(s)-1:], ".!?") {
		s += "."
	}
	return s
}

// fitFooter spaces the hints out as far as the width allows, then drops the ones before the last.
func fitFooter(items []string, width int) string {
	for len(items) > 0 {
		for _, gap := range []int{5, 3, 2} {
			if s := strings.Join(items, strings.Repeat(" ", gap)); lipgloss.Width(s) <= width-2 {
				return s
			}
		}
		if len(items) == 1 {
			break
		}
		items = append(append([]string{}, items[:len(items)-2]...), items[len(items)-1])
	}
	return ""
}
