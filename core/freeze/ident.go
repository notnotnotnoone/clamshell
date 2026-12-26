package freeze

import (
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"

	"golang.org/x/sys/windows"
)

// ProcID names one process instance. PIDs are reused, so Created is part of the identity.
type ProcID struct {
	PID     int    `json:"pid"`
	Created uint64 `json:"created"` // creation FILETIME; 0 = legacy record, match by PID only
	Name    string `json:"name,omitempty"`
}

// ErrGone means the process exited, or its PID now belongs to another process.
var ErrGone = errors.New("process is gone")

const stillActive = 259

// Identify returns the identity of the process that owns pid right now.
func Identify(pid int) (ProcID, error) {
	id := ProcID{PID: pid}
	h, err := open(id, 0)
	if errors.Is(err, ErrGone) {
		return ProcID{}, fmt.Errorf("identify %d: %w", pid, err)
	}
	if err == nil {
		defer windows.CloseHandle(h)
		id.Created, _, err = times(h)
		id.Name = imageName(h)
	}
	if err != nil || id.Name == "" {
		// Protected processes refuse a handle, but the system snapshot lists them.
		p, ok := find(pid)
		if !ok {
			return ProcID{}, fmt.Errorf("identify %d: %w", pid, ErrGone)
		}
		if id.Created != 0 && id.Created != p.created {
			return ProcID{}, fmt.Errorf("identify %d: %w", pid, ErrGone)
		}
		id.Created, id.Name = p.created, p.name
	}
	return id, nil
}

// Alive reports whether that exact process instance is still running.
func Alive(id ProcID) bool {
	h, err := open(id, 0)
	if err != nil {
		return !errors.Is(err, ErrGone)
	}
	_ = windows.CloseHandle(h)
	return true
}

// open returns a handle proven to belong to id. The handle keeps the PID from being
// reused, so everything done through it hits the right process.
func open(id ProcID, access uint32) (windows.Handle, error) {
	if id.PID <= 0 || id.PID > math.MaxUint32 {
		return 0, ErrGone
	}
	h, err := windows.OpenProcess(access|windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(id.PID))
	if err == windows.ERROR_INVALID_PARAMETER {
		return 0, ErrGone
	}
	if err != nil {
		p, ok := find(id.PID)
		if !ok || (id.Created != 0 && p.created != id.Created) {
			return 0, ErrGone
		}
		return 0, fmt.Errorf("open process %d: %w", id.PID, err)
	}
	created, exited, err := times(h)
	if err != nil {
		_ = windows.CloseHandle(h)
		return 0, fmt.Errorf("process times %d: %w", id.PID, err)
	}
	// OpenProcess rounds the PID down to a multiple of 4, so check which one it opened.
	opened, err := windows.GetProcessId(h)
	if exited || err != nil || opened != uint32(id.PID) || (id.Created != 0 && created != id.Created) {
		_ = windows.CloseHandle(h)
		return 0, ErrGone
	}
	return h, nil
}

// openToChange is open for calls that slow or stop a process. It refuses targets that
// cannot be undone safely.
func openToChange(id ProcID, access uint32) (windows.Handle, error) {
	if id.Created == 0 {
		return 0, fmt.Errorf("process %d: no creation time, cannot prove identity", id.PID)
	}
	if id.PID <= 4 || id.PID == os.Getpid() {
		return 0, fmt.Errorf("process %d: refusing to touch the system or ourselves", id.PID)
	}
	return open(id, access)
}

func times(h windows.Handle) (created uint64, exited bool, err error) {
	var c, e, k, u windows.Filetime
	if err := windows.GetProcessTimes(h, &c, &e, &k, &u); err != nil {
		return 0, false, err
	}
	return filetime(c), filetime(e) != 0 || hasExited(h), nil
}

// hasExited is needed because a dead process still opens while anyone holds a handle to it.
func hasExited(h windows.Handle) bool {
	var code uint32
	return windows.GetExitCodeProcess(h, &code) == nil && code != stillActive
}

func filetime(f windows.Filetime) uint64 {
	return uint64(f.HighDateTime)<<32 | uint64(f.LowDateTime)
}

func imageName(h windows.Handle) string {
	buf := make([]uint16, windows.MAX_LONG_PATH)
	n := uint32(len(buf))
	if err := windows.QueryFullProcessImageName(h, 0, &buf[0], &n); err != nil {
		return ""
	}
	return filepath.Base(windows.UTF16ToString(buf[:n]))
}
