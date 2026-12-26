package freeze

import (
	"errors"
	"fmt"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	ntdll                    = windows.NewLazySystemDLL("ntdll.dll")
	ntSuspendProcess         = ntdll.NewProc("NtSuspendProcess")
	ntResumeProcess          = ntdll.NewProc("NtResumeProcess")
	ntQueryInformationThread = ntdll.NewProc("NtQueryInformationThread")
)

const (
	threadSuspendCount = 35  // THREADINFOCLASS ThreadSuspendCount
	maxSuspendCount    = 127 // MAXIMUM_SUSPEND_COUNT
)

// ErrAlreadySuspended means someone else (a debugger, Windows, another tool, or a
// crashed Coma run that still has its own record) suspended the process first.
var ErrAlreadySuspended = errors.New("process is already suspended")

// Suspend freezes a running process. On any error the process was left as it was.
func Suspend(id ProcID) error {
	h, err := openToChange(id, windows.PROCESS_SUSPEND_RESUME)
	if err != nil {
		return fmt.Errorf("suspend: %w", err)
	}
	defer windows.CloseHandle(h)
	// Suspends nest, so a second one would survive our single resume.
	thread, frozen, err := oldestThread(id.PID)
	if errors.Is(err, ErrGone) {
		return fmt.Errorf("suspend %d: %w", id.PID, err)
	}
	if err == nil {
		defer windows.CloseHandle(thread)
		n, _ := suspendCount(thread)
		frozen = frozen || n > 0
	}
	if frozen {
		return fmt.Errorf("suspend %d: %w", id.PID, ErrAlreadySuspended)
	}
	if err := ntCall(ntSuspendProcess, h); err != nil {
		if hasExited(h) {
			err = ErrGone
		}
		return fmt.Errorf("suspend %d: %w", id.PID, err)
	}
	return nil
}

// Resume leaves a process that Suspend froze running, however many times it was
// suspended. It returns nil when the process is gone or the PID was reused.
func Resume(id ProcID) error {
	h, err := open(id, windows.PROCESS_SUSPEND_RESUME)
	if errors.Is(err, ErrGone) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("resume: %w", err)
	}
	defer windows.CloseHandle(h)
	thread, _, openErr := oldestThread(id.PID)
	if openErr == nil {
		defer windows.CloseHandle(thread)
	}
	for range maxSuspendCount + 1 {
		n, countErr := uint32(0), openErr
		if openErr == nil {
			n, countErr = suspendCount(thread)
		}
		if countErr == nil && n == 0 {
			return nil
		}
		if err := ntCall(ntResumeProcess, h); err != nil {
			if hasExited(h) {
				return nil
			}
			return fmt.Errorf("resume %d: %w", id.PID, err)
		}
		if countErr != nil {
			return nil // count unreadable: one resume undoes our one suspend
		}
	}
	return fmt.Errorf("resume %d: still suspended", id.PID)
}

// ntCall judges only the NTSTATUS. These calls never set the last error, so the one Go
// hands back is stale.
func ntCall(p *windows.LazyProc, h windows.Handle) error {
	r, _, _ := p.Call(uintptr(h))
	return ntError(uint32(r))
}

func ntError(status uint32) error {
	if int32(status) >= 0 {
		return nil
	}
	return windows.NTStatus(status)
}

// oldestThread opens the thread that stands for the whole process: apps suspend their own
// workers, and threads injected after a freeze run free, but the oldest one tells the truth.
func oldestThread(pid int) (h windows.Handle, allFrozen bool, err error) {
	p, ok := find(pid)
	if !ok || p.oldestTID == 0 {
		return 0, false, ErrGone
	}
	h, err = windows.OpenThread(windows.THREAD_QUERY_LIMITED_INFORMATION, false, p.oldestTID)
	return h, p.allFrozen, err
}

func suspendCount(thread windows.Handle) (n uint32, err error) {
	r, _, _ := ntQueryInformationThread.Call(uintptr(thread), threadSuspendCount, uintptr(unsafe.Pointer(&n)), unsafe.Sizeof(n), 0)
	return n, ntError(uint32(r))
}
