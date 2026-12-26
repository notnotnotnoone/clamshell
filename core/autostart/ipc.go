package autostart

import (
	"errors"
	"fmt"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	// ErrNoListener means no host is there to receive the signal.
	ErrNoListener = errors.New("no coma host is listening")
	// ErrListening means another process already receives this signal.
	ErrListening = errors.New("another coma host is already listening")
)

// ipcPrefix is a variable so tests cannot collide with a real host.
var ipcPrefix = `Local\Clamshell.`

// UseNamespace keeps this process apart from the user's real host. Only for tests.
func UseNamespace(ns string) { ipcPrefix = `Local\Clamshell.` + ns + "." }

func ipcName(name string) (*uint16, error) { return windows.UTF16PtrFromString(ipcPrefix + name) }

// ipcSecurity lets every process of this user in. By default objects made by an
// elevated host would refuse a normal `coma thaw`.
func ipcSecurity() (*windows.SecurityAttributes, error) {
	u, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return nil, err
	}
	sd, err := windows.SecurityDescriptorFromString("D:(A;;GA;;;" + u.User.Sid.String() + ")(A;;GA;;;SY)S:(ML;;NW;;;ME)")
	if err != nil {
		return nil, err
	}
	sa := &windows.SecurityAttributes{SecurityDescriptor: sd}
	sa.Length = uint32(unsafe.Sizeof(*sa))
	return sa, nil
}

// AcquireHost makes this process the only host. ok is false when there already
// is one. Windows releases it if the process dies.
//
// The lock is the mutex existing, not being owned: ownership belongs to an OS
// thread, and goroutines move between those.
func AcquireHost() (release func(), ok bool, err error) {
	name, err := ipcName("Host")
	if err != nil {
		return nil, false, err
	}
	sa, err := ipcSecurity()
	if err != nil {
		return nil, false, err
	}
	// HostRunning and other contenders hold the mutex open for an instant, which
	// looks like a host. Only believe it if it lasts.
	for try := 0; ; try++ {
		h, err := windows.CreateMutex(sa, false, name)
		if err == nil {
			var once sync.Once
			return func() { once.Do(func() { _ = windows.CloseHandle(h) }) }, true, nil
		}
		if h != 0 {
			_ = windows.CloseHandle(h)
		}
		if !errors.Is(err, windows.ERROR_ALREADY_EXISTS) && !errors.Is(err, windows.ERROR_ACCESS_DENIED) {
			return nil, false, fmt.Errorf("create host lock: %w", err)
		}
		if try == 5 {
			return nil, false, nil
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// HostRunning reports whether some process holds the host lock.
func HostRunning() bool {
	name, err := ipcName("Host")
	if err != nil {
		return false
	}
	h, err := windows.OpenMutex(windows.SYNCHRONIZE, false, name)
	if err != nil {
		return errors.Is(err, windows.ERROR_ACCESS_DENIED)
	}
	_ = windows.CloseHandle(h)
	return true
}

// Signal wakes the process listening for name, or returns ErrNoListener.
// Success means it was delivered, not that the host has acted on it yet.
func Signal(name string) error {
	n, err := ipcName(name)
	if err != nil {
		return err
	}
	h, err := windows.OpenEvent(windows.EVENT_MODIFY_STATE, false, n)
	if errors.Is(err, windows.ERROR_FILE_NOT_FOUND) {
		return fmt.Errorf("signal %s: %w", name, ErrNoListener)
	}
	if err != nil {
		return fmt.Errorf("signal %s: %w", name, err)
	}
	defer windows.CloseHandle(h)
	return windows.SetEvent(h)
}

// Listen receives signals for name until stop is called. Signals sent before
// Listen are never delivered. Repeated signals that were not received yet may
// merge into one. The channel is never closed, so a receive is always a signal.
//
// Different names have no order between them: a host that was busy should look
// at Thaw before Enter.
func Listen(name string) (signals <-chan struct{}, stop func(), err error) {
	n, err := ipcName(name)
	if err != nil {
		return nil, nil, err
	}
	sa, err := ipcSecurity()
	if err != nil {
		return nil, nil, err
	}
	var ev windows.Handle
	// Same as in AcquireHost: a sender may still have the event open. Starting
	// over with a new event, rather than sharing that one, also drops any signal
	// that was meant for a host that is gone.
	for try := 0; ; try++ {
		ev, err = windows.CreateEvent(sa, 0, 0, n)
		if err == nil {
			break
		}
		if ev != 0 {
			_ = windows.CloseHandle(ev)
		}
		if !errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
			return nil, nil, fmt.Errorf("listen for %s: %w", name, err)
		}
		if try == 10 {
			return nil, nil, fmt.Errorf("listen for %s: %w", name, ErrListening)
		}
		time.Sleep(20 * time.Millisecond)
	}
	quit, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		_ = windows.CloseHandle(ev)
		return nil, nil, err
	}

	ch := make(chan struct{})
	quitCh, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		for {
			// quit comes first: when both are set, the lowest index wins.
			got, err := windows.WaitForMultipleObjects([]windows.Handle{quit, ev}, false, windows.INFINITE)
			if err != nil || got != windows.WAIT_OBJECT_0+1 {
				return
			}
			select {
			case ch <- struct{}{}:
			case <-quitCh:
				return
			}
		}
	}()
	var once sync.Once
	stop = func() {
		once.Do(func() {
			close(quitCh)
			_ = windows.SetEvent(quit)
			<-done
			_ = windows.CloseHandle(ev)
			_ = windows.CloseHandle(quit)
		})
	}
	return ch, stop, nil
}
