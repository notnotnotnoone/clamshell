package host

import (
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	kernel32               = windows.NewLazySystemDLL("kernel32.dll")
	procPowerCreateRequest = kernel32.NewProc("PowerCreateRequest")
	procPowerSetRequest    = kernel32.NewProc("PowerSetRequest")
	procPowerClearRequest  = kernel32.NewProc("PowerClearRequest")
)

const (
	powerRequestSystemRequired    = 1
	powerRequestExecutionRequired = 3 // keeps desktop programs running in Modern Standby
)

type reasonContext struct {
	Version uint32
	Flags   uint32
	Reason  *uint16
	_       [2]uintptr // the rest of the union
}

// Awake keeps Windows from sleeping while the screen may still turn off. It uses a request handle
// because SetThreadExecutionState belongs to one OS thread, and goroutines move between those.
type Awake struct {
	mu sync.Mutex
	h  windows.Handle
}

func (a *Awake) Set(on bool) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !on {
		if a.h != 0 {
			_, _, _ = procPowerClearRequest.Call(uintptr(a.h), powerRequestSystemRequired)
			_, _, _ = procPowerClearRequest.Call(uintptr(a.h), powerRequestExecutionRequired)
			_ = windows.CloseHandle(a.h)
			a.h = 0
		}
		return nil
	}
	if a.h != 0 {
		return nil
	}
	reason, err := windows.UTF16PtrFromString("Coma Mode: a coding agent is working")
	if err != nil {
		return err
	}
	ctx := reasonContext{Flags: 1 /* POWER_REQUEST_CONTEXT_SIMPLE_STRING */, Reason: reason}
	r, _, err := procPowerCreateRequest.Call(uintptr(unsafe.Pointer(&ctx)))
	if h := windows.Handle(r); h == 0 || h == windows.InvalidHandle {
		return err
	}
	a.h = windows.Handle(r)
	if ok, _, err := procPowerSetRequest.Call(r, powerRequestSystemRequired); ok == 0 {
		_ = windows.CloseHandle(a.h)
		a.h = 0
		return err
	}
	_, _, _ = procPowerSetRequest.Call(r, powerRequestExecutionRequired) // extra, absent on old Windows
	return nil
}
