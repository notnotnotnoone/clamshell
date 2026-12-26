package autostart

import (
	"errors"
	"os"
	"runtime"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

func got(ch <-chan struct{}) bool {
	select {
	case <-ch:
		return true
	case <-time.After(200 * time.Millisecond):
		return false
	}
}

func TestOnlyOneHost(t *testing.T) {
	testPrefix(t)
	if HostRunning() {
		t.Fatal("no host yet")
	}
	var release func()
	done := make(chan struct{})
	go func() { // a locked goroutine takes its OS thread down with it
		defer close(done)
		runtime.LockOSThread()
		r, ok, err := AcquireHost()
		if !ok || err != nil {
			t.Errorf("ok=%v err=%v", ok, err)
		}
		release = r
	}()
	<-done
	if !HostRunning() {
		t.Fatal("the lock must not depend on the thread that took it")
	}
	if _, ok, err := AcquireHost(); ok || err != nil {
		t.Fatalf("second host: ok=%v err=%v", ok, err)
	}
	release()
	release()
	if HostRunning() {
		t.Fatal("still locked after release")
	}
	r, ok, err := AcquireHost()
	if !ok || err != nil {
		t.Fatalf("ok=%v err=%v", ok, err)
	}
	r()
}

func TestHostLockIsFreedByACrash(t *testing.T) {
	h := newHelper(t, "lock")
	_, err := SpawnHidden(h.exe)
	must(t, err)
	r := h.read("lock")
	if !HostRunning() {
		t.Fatal("not visible from another process")
	}
	if _, ok, _ := AcquireHost(); ok {
		t.Fatal("two hosts")
	}
	p, err := os.FindProcess(r.PID)
	must(t, err)
	must(t, p.Kill())
	eventually(t, "lock to be freed", func() bool { return !HostRunning() })
	release, ok, err := AcquireHost()
	if !ok || err != nil {
		t.Fatalf("ok=%v err=%v", ok, err)
	}
	release()
}

func TestSignalAcrossProcesses(t *testing.T) {
	h := newHelper(t, "listen")
	_, err := SpawnHidden(h.exe)
	must(t, err)
	r := h.read("listen")
	must(t, Signal("Thaw"))
	eventually(t, "signal to arrive", func() bool { _, err := os.Stat(h.dir + `\thawed`); return err == nil })
	h.stop("listen", r.PID)
	if err := Signal("Thaw"); !errors.Is(err, ErrNoListener) {
		t.Fatalf("err = %v", err)
	}
}

func TestSignals(t *testing.T) {
	testPrefix(t)
	if err := Signal("Enter"); !errors.Is(err, ErrNoListener) {
		t.Fatalf("err = %v", err)
	}
	enter, stopEnter, err := Listen("Enter")
	must(t, err)
	thaw, stopThaw, err := Listen("Thaw")
	must(t, err)
	defer stopThaw()
	if got(enter) {
		t.Fatal("a signal nobody listened for came through later")
	}
	for i := 0; i < 3; i++ {
		must(t, Signal("Enter"))
		if !got(enter) || got(enter) || got(thaw) {
			t.Fatal("want exactly one Enter and nothing else")
		}
	}
	if _, _, err := Listen("Enter"); !errors.Is(err, ErrListening) {
		t.Fatalf("second listener: %v", err)
	}

	must(t, Signal("Enter")) // never received
	time.Sleep(50 * time.Millisecond)
	stopEnter()
	stopEnter()
	if err := Signal("Enter"); !errors.Is(err, ErrNoListener) {
		t.Fatalf("after stop: %v", err)
	}
	enter2, stop2, err := Listen("Enter")
	must(t, err)
	defer stop2()
	if got(enter) || got(enter2) {
		t.Fatal("a stale signal came through")
	}
}

// A sender caught between opening and closing the event keeps it alive, set,
// after its host died. The next host must not see that signal.
func TestStaleEventKeptAliveBySender(t *testing.T) {
	testPrefix(t)
	n, err := ipcName("Enter")
	must(t, err)
	stale, err := windows.CreateEvent(nil, 0, 1, n)
	must(t, err)
	time.AfterFunc(70*time.Millisecond, func() { _ = windows.CloseHandle(stale) })
	ch, stop, err := Listen("Enter")
	must(t, err)
	defer stop()
	if got(ch) {
		t.Fatal("stale signal delivered")
	}
}
