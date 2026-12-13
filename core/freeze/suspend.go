package freeze

import (
	"golang.org/x/sys/windows"
)

var (
	ntdll       = windows.NewLazySystemDLL("ntdll.dll")
	suspendProc = ntdll.NewProc("NtSuspendProcess")
	resumeProc  = ntdll.NewProc("NtResumeProcess")
)

// Suspend freezes one PID. Caller must have decided via Decide + dry-run.
func Suspend(pid int) error {
	h, err := windows.OpenProcess(0x0800 /* PROCESS_SUSPEND_RESUME */, false, uint32(pid)) //nolint:staticcheck
	if err != nil {
		return err
	}
	defer windows.CloseHandle(h)
	r, _, e := suspendProc.Call(uintptr(h))
	if r != 0 {
		if e != nil && e != windows.Errno(0) {
			return e
		}
		return windows.Errno(r)
	}
	return nil
}

// Resume thaws one PID.
func Resume(pid int) error {
	h, err := windows.OpenProcess(0x0800, false, uint32(pid)) //nolint:staticcheck
	if err != nil {
		return err
	}
	defer windows.CloseHandle(h)
	r, _, e := resumeProc.Call(uintptr(h))
	if r != 0 {
		if e != nil && e != windows.Errno(0) {
			return e
		}
		return windows.Errno(r)
	}
	return nil
}
