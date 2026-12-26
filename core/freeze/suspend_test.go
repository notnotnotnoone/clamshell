package freeze

import (
	"errors"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const frozenWait = 300 * time.Millisecond

func (r *labRat) mustBeFrozen() {
	r.t.Helper()
	r.send("ping")
	if s, ok := r.reply(frozenWait); ok {
		r.t.Fatalf("frozen rat answered %q", s)
	}
}

// mustThaw expects the ping sent while frozen to be answered now.
func (r *labRat) mustThaw() {
	r.t.Helper()
	if s, ok := r.reply(answerWait); !ok || s != "pong" {
		r.t.Fatalf("rat is still frozen (%q)", s)
	}
}

// rawSuspend is a suspend that bypasses our nesting guard, as another tool would.
func rawSuspend(t *testing.T, id ProcID) {
	t.Helper()
	h, err := open(id, windows.PROCESS_SUSPEND_RESUME)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(h)
	if err := ntCall(ntSuspendProcess, h); err != nil {
		t.Fatal(err)
	}
}

func TestSuspendDoesNotNest(t *testing.T) {
	r := startRat(t)
	if err := Suspend(r.id); err != nil {
		t.Fatal(err)
	}
	r.mustBeFrozen()
	if err := Suspend(r.id); !errors.Is(err, ErrAlreadySuspended) {
		t.Fatalf("second Suspend: %v", err)
	}
	thread, _, err := oldestThread(r.id.PID)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(thread)
	if n, err := suspendCount(thread); n != 1 || err != nil {
		t.Fatalf("suspend count %d (%v), want 1", n, err)
	}
	if err := Resume(ProcID{PID: r.id.PID, Created: r.id.Created + 1}); err != nil {
		t.Fatalf("Resume of a reused PID: %v", err)
	}
	if s, ok := r.reply(frozenWait); ok {
		t.Fatalf("Resume of a reused PID woke the new owner: %q", s)
	}
	if err := Resume(r.id); err != nil {
		t.Fatal(err)
	}
	r.mustThaw()
	if err := Resume(r.id); err != nil {
		t.Fatalf("Resume must be idempotent: %v", err)
	}
	r.mustRun("after the second resume")
}

func TestResumeUndoesNestedSuspends(t *testing.T) {
	r := startRat(t)
	for range 3 {
		rawSuspend(t, r.id)
	}
	r.mustBeFrozen()
	if err := Resume(ProcID{PID: r.id.PID}); err != nil { // legacy record
		t.Fatal(err)
	}
	r.mustThaw()
}

func TestSuspendByCrashedProcess(t *testing.T) {
	r, crasher := startRat(t), startRat(t)
	crasher.askJSON("suspend", r.id)
	crasher.kill()
	r.mustBeFrozen()
	if err := Resume(r.id); err != nil {
		t.Fatal(err)
	}
	r.mustThaw()
}

func TestSuspendResumeOfDeadProcess(t *testing.T) {
	r := startRat(t)
	r.kill()
	if err := Suspend(r.id); !errors.Is(err, ErrGone) {
		t.Fatalf("Suspend: %v", err)
	}
	if err := Resume(r.id); err != nil {
		t.Fatalf("Resume: %v", err)
	}
}

func TestProcessDyingWhileFrozen(t *testing.T) {
	r := startRat(t)
	if err := Suspend(r.id); err != nil {
		t.Fatal(err)
	}
	r.kill()
	if err := Resume(r.id); err != nil {
		t.Fatal(err)
	}
}

func TestNTStatus(t *testing.T) {
	if err := ntError(0x00000102); err != nil { // STATUS_TIMEOUT is a success code
		t.Fatalf("success status: %v", err)
	}
	if err := ntError(0xC0000022); err != windows.STATUS_ACCESS_DENIED {
		t.Fatalf("failure status: %v", err)
	}
}

// worker opens a thread of the rat that is not its oldest one.
func (r *labRat) worker() windows.Handle {
	r.t.Helper()
	p, ok := find(r.id.PID)
	if !ok {
		r.t.Fatal("rat not in snapshot")
	}
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPTHREAD, 0)
	if err != nil {
		r.t.Fatal(err)
	}
	defer windows.CloseHandle(snap)
	e := windows.ThreadEntry32{Size: uint32(unsafe.Sizeof(windows.ThreadEntry32{}))}
	for err = windows.Thread32First(snap, &e); err == nil; err = windows.Thread32Next(snap, &e) {
		if int(e.OwnerProcessID) == r.id.PID && e.ThreadID != p.oldestTID {
			h, err := windows.OpenThread(windows.THREAD_SUSPEND_RESUME, false, e.ThreadID)
			if err != nil {
				r.t.Fatal(err)
			}
			r.t.Cleanup(func() { _ = windows.CloseHandle(h) })
			return h
		}
	}
	r.t.Fatal("rat has one thread")
	return 0
}

// resumeThread returns the suspend count from before the call.
func resumeThread(t *testing.T, h windows.Handle) uint32 {
	t.Helper()
	n, err := windows.ResumeThread(h)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

// A thread injected after the freeze runs free. It must not hide the other frozen ones.
func TestResumeWithOneThreadRunning(t *testing.T) {
	r := startRat(t)
	rawSuspend(t, r.id)
	rawSuspend(t, r.id)
	w := r.worker()
	resumeThread(t, w)
	resumeThread(t, w)
	r.mustBeFrozen()
	if err := Resume(r.id); err != nil {
		t.Fatal(err)
	}
	r.mustThaw()
}

func TestAppSuspendedWorkerIsKept(t *testing.T) {
	r := startRat(t)
	w := r.worker()
	if _, _, err := kernel32.NewProc("SuspendThread").Call(uintptr(w)); err != windows.Errno(0) {
		t.Fatal(err)
	}
	if err := Resume(r.id); err != nil { // recorded, but Coma died before suspending it
		t.Fatal(err)
	}
	if err := Suspend(r.id); err != nil {
		t.Fatal(err)
	}
	if err := Resume(r.id); err != nil {
		t.Fatal(err)
	}
	if n := resumeThread(t, w); n != 1 {
		t.Fatalf("worker suspend count %d, want the app's own 1", n)
	}
	r.mustRun("after resuming the worker")
}

func BenchmarkSnapshot(b *testing.B) {
	for b.Loop() {
		if _, err := snapshot(); err != nil {
			b.Fatal(err)
		}
	}
}
