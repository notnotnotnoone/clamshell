package session

import (
	"crypto/rand"
	"errors"
	"io/fs"
	"os"
	"time"
)

// A thaw announces itself in a small file next to the state, so that an Enter running in any
// process stops at its next step instead of making the thaw wait or freezing behind its back.
// Each request has its own content: an Enter ignores the one that was there before it started.
type thawRequest struct{ path string }

const unreadable = "?"

func (r thawRequest) announce() (id string) {
	id = rand.Text()
	for range 5 {
		err := os.WriteFile(r.path, []byte(id), 0o600)
		if err == nil || errors.Is(err, fs.ErrNotExist) { // no folder: nothing was ever frozen
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	return id
}

func (r thawRequest) current() string {
	for range 5 {
		b, err := os.ReadFile(r.path)
		if errors.Is(err, fs.ErrNotExist) {
			return ""
		}
		if err == nil && len(b) > 0 {
			return string(b)
		}
		time.Sleep(2 * time.Millisecond) // being written or deleted
	}
	return unreadable
}

// newSince reports a request other than the one seen earlier.
func (r thawRequest) newSince(seen string) bool {
	cur := r.current()
	return cur != "" && cur != seen
}

// clear removes our own request and leaves that of another waiting thaw.
func (r thawRequest) clear(id string) {
	if r.current() == id {
		_ = os.Remove(r.path)
	}
}
