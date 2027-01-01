package host

import (
	"errors"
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
	powerRequestDisplayRequired   = 0
	powerRequestSystemRequired    = 1
	powerRequestExecutionRequired = 3 // keeps desktop programs running in Modern Standby
)

// reasonContext matches REASON_CONTEXT from winnt.h. The reason buffer is owned by Awake and must
// outlive the handle.
type reasonContext struct {
	Version uint32
	Flags   uint32
	Reason  *uint16
	_       [2]uintptr // the rest of the union
}

// Pointers passed to Win32: the kernel may read what they point to while the call is in flight.
//
//go:uintptrescapes
func callProc(p *windows.LazyProc, args ...uintptr) (uintptr, uintptr, error) {
	return p.Call(args...)
}

// Awake keeps Windows from sleeping while the screen may still turn off. It uses a request handle
// because SetThreadExecutionState belongs to one OS thread, and goroutines move between those.
type Awake struct {
	mu      sync.Mutex
	h       windows.Handle
	reason  []uint16
	ctx     *reasonContext
	display bool
}

func (a *Awake) release() {
	if a.h != 0 {
		_, _, _ = procPowerClearRequest.Call(uintptr(a.h), powerRequestDisplayRequired)
		_, _, _ = procPowerClearRequest.Call(uintptr(a.h), powerRequestSystemRequired)
		_, _, _ = procPowerClearRequest.Call(uintptr(a.h), powerRequestExecutionRequired)
		_ = windows.CloseHandle(a.h)
	}
	a.h = 0
	a.reason = nil
	a.ctx = nil
	a.display = false
}

// Set turns the system wide hold on or off: the lid may close without sleeping and the host keeps
// running. The display can still turn off.
func (a *Awake) Set(on bool) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !on {
		a.release()
		return nil
	}
	if a.h != 0 {
		return nil
	}
	buf, err := windows.UTF16FromString("Coma Mode: a coding agent is working")
	if err != nil {
		return err
	}
	a.reason = buf
	a.ctx = &reasonContext{Flags: 1 /* POWER_REQUEST_CONTEXT_SIMPLE_STRING */, Reason: &a.reason[0]}
	r, _, err := callProc(procPowerCreateRequest, uintptr(unsafe.Pointer(a.ctx)))
	if h := windows.Handle(r); h == 0 || h == windows.InvalidHandle {
		a.release()
		return err
	}
	a.h = windows.Handle(r)
	if ok, _, err := callProc(procPowerSetRequest, r, powerRequestSystemRequired); ok == 0 {
		a.release()
		return err
	}
	_, _, _ = callProc(procPowerSetRequest, r, powerRequestExecutionRequired) // extra, absent on old Windows
	return nil
}

// SetDisplay keeps the display on so Windows cannot enter Modern Standby from its idle timer. On a
// Modern Standby laptop on battery, Windows switches to restricted standby ("Austerity") below the
// Energy Saver threshold and then suspends desktop apps regardless of the system request. This hold
// is only needed for that low battery case; above it the display can sleep normally.
func (a *Awake) SetDisplay(on bool) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if on {
		if a.h == 0 {
			return errors.New("display hold without a system hold")
		}
		if a.display {
			return nil
		}
		if ok, _, err := callProc(procPowerSetRequest, uintptr(a.h), powerRequestDisplayRequired); ok == 0 {
			return err
		}
		a.display = true
		return nil
	}
	if a.h == 0 || !a.display {
		return nil
	}
	if ok, _, err := callProc(procPowerClearRequest, uintptr(a.h), powerRequestDisplayRequired); ok == 0 {
		return err
	}
	a.display = false
	return nil
}
