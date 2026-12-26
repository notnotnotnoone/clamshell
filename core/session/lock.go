package session

import (
	"errors"
	"fmt"
	"runtime"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// LockName serializes enter, thaw and recover across processes.
const LockName = `Local\Clamshell.State`

// ErrBusy means another process or goroutine kept the state lock for the whole timeout.
var ErrBusy = errors.New("another coma command is still working")

// NamedLock returns a lock backed by a named mutex. Goroutines exclude each other too.
func NamedLock(name string) func(timeout time.Duration) (func(), error) {
	return func(timeout time.Duration) (func(), error) {
		acquired := make(chan error, 1)
		done := make(chan struct{})
		freed := make(chan struct{})
		// Windows ties mutex ownership to a thread, so one parked goroutine owns it throughout.
		go func() {
			defer close(freed)
			runtime.LockOSThread()
			defer runtime.UnlockOSThread()
			h, err := openMutex(name)
			if err != nil {
				acquired <- fmt.Errorf("open lock: %w", err)
				return
			}
			defer windows.CloseHandle(h)
			ev, err := windows.WaitForSingleObject(h, uint32(timeout.Milliseconds()))
			switch ev {
			case windows.WAIT_OBJECT_0, windows.WAIT_ABANDONED: // abandoned: the owner died, now it is ours
			case uint32(windows.WAIT_TIMEOUT):
				acquired <- ErrBusy
				return
			default:
				acquired <- fmt.Errorf("wait for lock: %w", err)
				return
			}
			acquired <- nil
			<-done
			_ = windows.ReleaseMutex(h)
		}()
		if err := <-acquired; err != nil {
			return nil, err
		}
		return sync.OnceFunc(func() {
			close(done)
			<-freed
		}), nil
	}
}

func openMutex(name string) (windows.Handle, error) {
	p, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return 0, err
	}
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return 0, err
	}
	// By default a mutex made by an elevated coma refuses a normal one.
	sd, err := windows.SecurityDescriptorFromString("D:(A;;GA;;;" + user.User.Sid.String() + ")(A;;GA;;;SY)(A;;GA;;;BA)S:(ML;;NW;;;ME)")
	if err != nil {
		return 0, err
	}
	sa := windows.SecurityAttributes{SecurityDescriptor: sd}
	sa.Length = uint32(unsafe.Sizeof(sa))
	h, err := windows.CreateMutex(&sa, false, p)
	if h == 0 {
		return 0, err
	}
	return h, nil // err is ERROR_ALREADY_EXISTS when we opened an existing one
}
