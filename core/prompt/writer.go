// Package prompt keeps a managed block of instructions inside the user's agent instruction files.
package prompt

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

const (
	Start = "<!-- coma:start -->"
	End   = "<!-- coma:end -->"
)

// Snippet is what agents read. Most tasks run while the laptop is awake, and coma may not be on the agent's
// PATH, so it says what to do in both cases.
const Snippet = "This laptop may be running lid-shut (Coma). At the end of each task run `coma check`. If mode is normal, or the command is missing, carry on as usual. If coma: keep working heads-down, save often, queue questions, close browsers right after use. If deep-coma: text-only, 1 quick snap max then close, no dev servers, queue everything. Never wait for the user in coma or deep-coma."

// oldSnippet is what versions before the `coma check` wording installed.
const oldSnippet = "Running lid-shut in Coma. Check coma status at end of each task. If coma: keep working heads-down, save often, queue questions, close browsers right after use. If deep-coma: text-only, 1 quick snap max then close, no dev servers, queue everything. Never wait for user in coma."

// ErrNotUTF8 is returned instead of corrupting a UTF-16 or binary file.
var ErrNotUTF8 = errors.New("file is not UTF-8 text; save it as UTF-8 first")

const bom = "\uFEFF"

// block is the byte range of one managed block, whole lines including the last newline.
type block struct {
	from, to int
	complete bool // has its End marker
}

func findBlocks(s string) []block {
	var out []block
	open := false // the last block still awaits its End
	ours := false // the previous line was a Start marker
	pos := 0
	for line := range strings.SplitAfterSeq(s, "\n") {
		next := pos + len(line)
		text := strings.TrimSpace(line)
		switch {
		case text == Start:
			out = append(out, block{from: pos, to: next})
			open, ours = true, true
			pos = next
			continue
		case open && text == End:
			out[len(out)-1].to, out[len(out)-1].complete = next, true
			open = false
		case ours && (text == Snippet || text == oldSnippet):
			// Without an End marker, only text known to be ours may be claimed.
			out[len(out)-1].to = next
		}
		ours = false
		pos = next
	}
	return out
}

// cut removes a block together with the blank line that set it apart.
func cut(s string, b block) string {
	before, after := s[:b.from], s[b.to:]
	switch {
	case strings.TrimSpace(after) == "":
		return dropNewline(before)
	case strings.TrimSpace(before) == "":
		return strings.TrimLeft(after, "\r\n")
	case strings.HasSuffix(dropNewline(before), "\n") && strings.TrimLeft(after, "\r\n") != after:
		return dropNewline(before) + after
	}
	return before + after
}

func dropNewline(s string) string {
	return strings.TrimSuffix(strings.TrimSuffix(s, "\n"), "\r")
}

// cutFrom removes all blocks from index first on, last to first so earlier offsets stay valid.
func cutFrom(s string, first int) string {
	bs := findBlocks(s)
	for i := len(bs) - 1; i >= first; i-- {
		s = cut(s, bs[i])
	}
	return s
}

func withBlock(s string) string {
	nl := "\n"
	if strings.Count(s, "\r\n")*2 > strings.Count(s, "\n") {
		nl = "\r\n"
	}
	text := Start + nl + Snippet + nl + End + nl
	s = cutFrom(s, 1)
	if bs := findBlocks(s); len(bs) > 0 {
		return s[:bs[0].from] + text + s[bs[0].to:]
	}
	if s == "" {
		return text
	}
	// Exactly one newline, so that cut can restore the original byte for byte.
	return s + nl + text
}

// read returns the text without its byte order mark, which is returned separately.
func read(path string) (mark, text string, err error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return "", "", err
	}
	if bytes.IndexByte(b, 0) >= 0 || bytes.HasPrefix(b, []byte{0xFF, 0xFE}) || bytes.HasPrefix(b, []byte{0xFE, 0xFF}) {
		return "", "", ErrNotUTF8
	}
	if text, ok := strings.CutPrefix(string(b), bom); ok {
		return bom, text, nil
	}
	return "", string(b), nil
}

// IsInstalled reports whether path contains a complete managed block, current or from an older version.
func IsInstalled(path string) bool {
	_, s, err := read(path)
	if err != nil {
		return false
	}
	for _, b := range findBlocks(s) {
		if b.complete {
			return true
		}
	}
	return false
}

// Outdated reports whether path contains a managed block that Install would change.
func Outdated(path string) bool {
	_, s, err := read(path)
	return err == nil && IsInstalled(path) && withBlock(s) != s
}

// RefreshInstalled updates outdated blocks and returns the paths it changed. It never adds a block
// to a file that has none, and goes on past errors.
func RefreshInstalled(paths ...string) (updated []string, err error) {
	for _, p := range paths {
		if !Outdated(p) {
			continue
		}
		if e := Install(p); e != nil {
			err = errors.Join(err, e)
			continue
		}
		updated = append(updated, p)
	}
	return updated, err
}

// Install leaves exactly one up-to-date block in path: it updates an existing block in place, or appends one.
// The first change to a file that has content keeps a copy in path.bak.
func Install(path string) error {
	mark, cur, err := read(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	next := withBlock(cur)
	if next == cur {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	if err := backup(path+".bak", mark, cur); err != nil {
		return err
	}
	return writeFile(path, []byte(mark+next))
}

// backup never replaces a copy of the user's own text. It only replaces one that is blank or already
// contains our block, and only with a copy that does not.
func backup(path, mark, cur string) error {
	if strings.TrimSpace(cur) == "" {
		return nil
	}
	_, old, err := read(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return nil // unreadable to us, but it is the user's: leave it alone
	case strings.TrimSpace(old) != "" && (len(findBlocks(old)) == 0 || len(findBlocks(cur)) > 0):
		return nil
	}
	return writeFile(path, []byte(mark+cur))
}

// Uninstall removes every managed block and the spacing Install added. A missing file is fine.
func Uninstall(path string) error {
	mark, cur, err := read(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	next := cutFrom(cur, 0)
	if next == cur {
		return nil
	}
	return writeFile(path, []byte(mark+next))
}
