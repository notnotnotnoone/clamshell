// Package state stores the undo record of a Coma session.
package state

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"golang.org/x/sys/windows"

	"clamshell/core/freeze"
)

// Version 2 records creation times and originals. Version 0 is the old PID-only format.
const Version = 2

// ErrCorrupt means the file was read but its content is not a state record.
var ErrCorrupt = errors.New("state file is corrupt")

// File holds everything needed to undo a Coma session.
type File struct {
	Version      int                `json:"version"`
	OriginalPlan string             `json:"originalPlan"`
	ComaPlan     string             `json:"comaPlan"`
	Frozen       []freeze.ProcID    `json:"frozen"`
	Throttled    []freeze.Throttled `json:"throttled,omitempty"`
	Host         freeze.ProcID      `json:"host"` // zero once a thaw was tried, so leftovers never look live
	Boot         string             `json:"boot,omitempty"`
	Mode         string             `json:"mode"`
	At           string             `json:"at"`
	Trigger      string             `json:"trigger,omitempty"`
	Attempts     int                `json:"attempts,omitempty"` // thaws that left something behind
}

// UnmarshalJSON also accepts the old format: PIDs as plain numbers, and daemonPid.
func (f *File) UnmarshalJSON(b []byte) error {
	type plain File
	raw := struct {
		*plain
		Frozen    []json.RawMessage `json:"frozen"`
		Throttled []json.RawMessage `json:"throttled"`
		DaemonPID int               `json:"daemonPid"`
	}{plain: (*plain)(f)}
	if err := json.Unmarshal(b, &raw); err != nil {
		return err
	}
	f.Frozen, f.Throttled = nil, nil
	for _, r := range raw.Frozen {
		var id freeze.ProcID
		if err := unmarshalProc(r, &id, &id.PID); err != nil {
			return err
		}
		f.Frozen = append(f.Frozen, id)
	}
	for _, r := range raw.Throttled {
		var t freeze.Throttled
		if err := unmarshalProc(r, &t, &t.PID); err != nil {
			return err
		}
		f.Throttled = append(f.Throttled, t)
	}
	if f.Host.PID == 0 {
		f.Host.PID = raw.DaemonPID
	}
	return nil
}

func unmarshalProc(b []byte, record any, pid *int) error {
	if json.Unmarshal(b, pid) == nil {
		return nil
	}
	return json.Unmarshal(b, record)
}

// Write replaces the file atomically. When it returns nil the record is on disk.
func Write(path string, f File) error {
	f.Version = Version
	b, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	_, err = tmp.Write(b)
	if err == nil {
		err = tmp.Sync()
	}
	if err = errors.Join(err, tmp.Close()); err == nil {
		err = retry(3*time.Second, func() error { return os.Rename(tmp.Name(), path) })
	}
	if err != nil {
		_ = os.Remove(tmp.Name())
	}
	return err
}

// Read returns fs.ErrNotExist when there is no record and ErrCorrupt when it makes no sense.
// Any other error means the file is there but could not be read right now.
func Read(path string) (File, error) {
	var b []byte
	err := retry(500*time.Millisecond, func() (err error) {
		b, err = os.ReadFile(path)
		return err
	})
	if err != nil {
		return File{}, err
	}
	var f File
	if err := json.Unmarshal(b, &f); err != nil {
		return File{}, fmt.Errorf("%w: %s: %v", ErrCorrupt, path, err)
	}
	return f, nil
}

// Remove deletes the record. A missing file is fine.
func Remove(path string) error {
	err := retry(3*time.Second, func() error { return os.Remove(path) })
	if errors.Is(err, fs.ErrNotExist) {
		err = nil
	}
	sweepTemp(path)
	return err
}

// SetAside keeps a corrupt record for inspection and returns its new path.
func SetAside(path string) (string, error) {
	bad := path + ".bad"
	return bad, retry(3*time.Second, func() error { return os.Rename(path, bad) })
}

// sweepTemp deletes temp files of writers that died. The age limit spares a writer at work.
func sweepTemp(path string) {
	found, _ := filepath.Glob(path + ".*.tmp")
	for _, p := range found {
		if st, err := os.Stat(p); err == nil && time.Since(st.ModTime()) > time.Minute {
			_ = os.Remove(p)
		}
	}
}

// retry waits out antivirus and indexers, which briefly hold files they have just seen.
func retry(budget time.Duration, op func() error) error {
	deadline := time.Now().Add(budget)
	for wait := 2 * time.Millisecond; ; wait = min(2*wait, 100*time.Millisecond) {
		err := op()
		busy := errors.Is(err, windows.ERROR_SHARING_VIOLATION) ||
			errors.Is(err, windows.ERROR_LOCK_VIOLATION) ||
			errors.Is(err, windows.ERROR_ACCESS_DENIED)
		if !busy || time.Now().After(deadline) {
			return err
		}
		time.Sleep(wait)
	}
}
