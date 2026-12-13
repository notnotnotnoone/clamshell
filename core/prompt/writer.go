package prompt

import (
	"os"
	"path/filepath"
	"strings"
)

const (
	Start = "<!-- coma:start -->"
	End   = "<!-- coma:end -->"
)

// Snippet is the frozen autonomous prompt.
const Snippet = "Running lid-shut in Coma. Check coma status at end of each task. If coma: keep working heads-down, save often, queue questions, close browsers right after use. If deep-coma: text-only, 1 quick snap max then close, no dev servers, queue everything. Never wait for user in coma."

// IsInstalled reports whether path exists and contains the managed coma prompt markers.
func IsInstalled(path string) bool {
	b, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	s := string(b)
	return strings.Contains(s, Start) && strings.Contains(s, End)
}

// Install appends managed block with .bak backup. Idempotent.
func Install(path string) error {
	var cur string
	if b, err := os.ReadFile(path); err == nil {
		cur = string(b)
	} else if !os.IsNotExist(err) {
		return err
	}
	if strings.Contains(cur, Start) && strings.Contains(cur, Snippet) {
		return nil // already installed
	}
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}
	if cur != "" {
		if err := os.WriteFile(path+".bak", []byte(cur), 0600); err != nil {
			return err
		}
	}
	block := "\n" + Start + "\n" + Snippet + "\n" + End + "\n"
	return os.WriteFile(path, []byte(cur+block), 0600)
}

// Uninstall removes managed block, restores nothing else.
func Uninstall(path string) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	s := string(b)
	start := strings.Index(s, Start)
	if start < 0 {
		return nil
	}
	end := strings.Index(s[start:], End)
	if end < 0 {
		return nil
	}
	end += start + len(End)
	s = s[:start] + s[end:]
	return os.WriteFile(path, []byte(s), 0600)
}
