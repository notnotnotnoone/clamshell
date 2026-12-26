package session

import (
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strconv"
	"sync"
	"testing"
	"time"

	"golang.org/x/sys/windows"

	"clamshell/core/freeze"
	"clamshell/core/power"
	"clamshell/core/proc"
	"clamshell/core/state"
)

func TestEnterThenThaw(t *testing.T) {
	m, path := newMachine(), statePath(t)
	before := m.snapshot()
	e, _ := m.engine(path)
	rep, err := e.Enter(25, "lid")
	must(t, err)
	if rep.Frozen != 8 || rep.Throttled != 4 || len(rep.Warnings) != 0 {
		t.Fatalf("report %+v", rep)
	}
	assertComa(t, m, e)
	if f, _ := e.Current(); f.Trigger != "lid" || f.Host != e.Self || f.Mode != ModeComa {
		t.Fatalf("record %+v", f)
	}

	cli, _ := m.engine(path)
	if _, err := cli.Enter(25, ""); !errors.Is(err, ErrActive) {
		t.Fatalf("second enter: %v", err)
	}
	if healed, err := cli.Recover(); healed || err != nil {
		t.Fatalf("recover touched a live session: %v %v", healed, err)
	}
	assertComa(t, m, e)

	must(t, e.SetDeep(true, 15))
	if f, _ := cli.Current(); f.Mode != ModeDeep {
		t.Fatal("not deep")
	}
	must(t, e.SetDeep(false, 25))
	if f, _ := cli.Current(); f.Mode != ModeComa {
		t.Fatal("still deep")
	}

	rep, err = cli.Thaw()
	must(t, err)
	if rep.Frozen != 8 || rep.Throttled != 4 {
		t.Fatalf("thaw report %+v", rep)
	}
	assertNormal(t, m, path, before)
	_, err = e.Thaw()
	must(t, err)
	assertNormal(t, m, path, before)
	if err := e.SetDeep(true, 15); !errors.Is(err, ErrNotActive) {
		t.Fatalf("SetDeep without a session: %v", err)
	}
	if entries, _ := os.ReadDir(filepath.Dir(path)); len(entries) != 0 {
		t.Fatalf("files left behind: %v", entries)
	}
}

// run reports whether call returned, or false when it crashed.
func run(in *injector, call func()) bool {
	done := make(chan struct{})
	go func() { defer close(done); call() }()
	select {
	case <-done:
		return true
	case <-in.crashed:
		return false
	}
}

// eachFault breaks every step in every way. A clean run (step 0) tells how many steps there are.
func eachFault(t *testing.T, try func(t *testing.T, kind fault, at int) (steps int)) {
	t.Helper()
	steps := try(t, noFault, 0)
	t.Logf("%d steps", steps)
	for _, kind := range []fault{failBefore, failAfter, panicBefore, panicAfter, crashBefore, crashAfter} {
		for at := 1; at <= steps; at++ {
			t.Run(fmt.Sprintf("%d/%d", kind, at), func(t *testing.T) {
				t.Parallel()
				try(t, kind, at)
			})
		}
	}
}

func TestEveryFaultInEnter(t *testing.T) {
	eachFault(t, func(t *testing.T, kind fault, at int) int {
		m, path := newMachine(), statePath(t)
		before := m.snapshot()
		e, in := m.engine(path)
		in.kind, in.at = kind, at
		var err error
		returned := run(in, func() { _, err = e.Enter(25, "") })
		if at > 0 && in.hit == "" {
			t.Fatal("fault not reached")
		}
		steps := in.n
		switch {
		case !returned:
			m.kill(e.Self.PID)
			next, _ := m.engine(path)
			switch at % 3 { // three ways back
			case 0:
				_, err = next.Recover()
				must(t, err)
			case 1:
				_, err = next.Thaw()
				must(t, err)
			case 2:
				_, err = next.Enter(25, "")
				must(t, err)
				assertComa(t, m, next)
				_, err = next.Thaw()
				must(t, err)
			}
		case err != nil:
			// Already back to normal.
		case kind == panicBefore || kind == panicAfter:
			t.Fatalf("panic in %s was swallowed", in.hit)
		default:
			assertComa(t, m, e)
			_, err = e.Thaw()
			must(t, err)
		}
		assertNormal(t, m, path, before)
		return steps
	})
}

func TestEveryFaultInThawAndRecover(t *testing.T) {
	for _, crashAt := range []int{0, 9, 35} { // a full session, and two that died halfway
		for _, recovers := range []bool{false, true} {
			t.Run(fmt.Sprintf("%d/%v", crashAt, recovers), func(t *testing.T) {
				eachFault(t, func(t *testing.T, kind fault, at int) int {
					m, path := newMachine(), statePath(t)
					before := m.snapshot()
					host, in := m.engine(path)
					in.kind, in.at = crashAfter, crashAt
					run(in, func() { _, _ = host.Enter(25, "") })
					m.kill(host.Self.PID)

					e, in := m.engine(path)
					in.kind, in.at = kind, at
					returned := run(in, func() {
						defer func() { _ = recover() }()
						if recovers {
							_, _ = e.Recover()
						} else {
							_, _ = e.Thaw()
						}
					})
					if at > 0 && in.hit == "" {
						t.Fatal("fault not reached")
					}
					steps := in.n
					if !returned {
						m.kill(e.Self.PID)
					}
					last, _ := m.engine(path)
					_, err := last.Thaw()
					must(t, err)
					assertNormal(t, m, path, before)
					return steps
				})
			})
		}
	}
}

// The System log of 2026-12-18: a thaw raced a running enter, Coma came back after the restore,
// and the next enter took Coma for the user's plan. The machine stayed in Coma for five days.
func TestRecordedStuckInComaSequence(t *testing.T) {
	m, path := newMachine(), statePath(t)
	before := m.snapshot()
	e, _ := m.engine(path)
	cli, _ := m.engine(path)
	cli.Lock = func(time.Duration) (func(), error) { return nil, ErrBusy } // the old version had no lock
	classify := e.Classify
	e.Classify = func() ([]proc.Verdict, error) {
		f, err := state.Read(path)
		must(t, err)
		_, err = cli.Thaw()
		must(t, err)
		m.plans[f.ComaPlan], m.active = power.ComaName, f.ComaPlan // the late activation
		return classify()
	}
	if _, err := e.Enter(25, ""); !errors.Is(err, ErrAborted) {
		t.Fatalf("enter went on after a thaw: %v", err)
	}
	assertNormal(t, m, path, before)

	// A machine the old version already broke: Coma active, nothing on record.
	m.plans["cccccccc-0000-0000-0000-00000000dead"] = power.ComaName
	m.active = "cccccccc-0000-0000-0000-00000000dead"
	e, _ = m.engine(path)
	_, err := e.Enter(25, "")
	must(t, err)
	if f, _ := e.Current(); f.OriginalPlan != balanced {
		t.Fatalf("recorded %s as the original plan", f.OriginalPlan)
	}
	_, err = e.Thaw()
	must(t, err)
	before.Active = balanced
	assertNormal(t, m, path, before)

	// The same with the old version's file, which names a Coma plan as the original.
	m.plans["cccccccc-0000-0000-0000-00000000dead"] = power.ComaName
	m.plans["cccccccc-0000-0000-0000-00000000beef"] = power.ComaName
	m.active = "cccccccc-0000-0000-0000-00000000beef"
	old := `{"originalPlan":"cccccccc-0000-0000-0000-00000000dead","comaPlan":"cccccccc-0000-0000-0000-00000000beef","frozen":[100],"throttled":[108],"daemonPid":5004,"mode":"coma"}`
	must(t, os.WriteFile(path, []byte(old), 0o600))
	if _, active := e.Current(); active {
		t.Fatal("a PID without a creation time counts as a live host")
	}
	healed, err := e.Recover()
	if !healed || err != nil {
		t.Fatal(healed, err)
	}
	if m.active != balanced || len(m.plans) != 2 {
		t.Fatalf("active %s, plans %v", m.active, m.plans)
	}
}

// A thaw that does not get the lock (its holder hangs) must still win at any point of an Enter.
func TestThawWithoutLockAtEveryStepOfEnter(t *testing.T) {
	for at := 1; ; at++ {
		m, path := newMachine(), statePath(t)
		before := m.snapshot()
		e, in := m.engine(path)
		cli, _ := m.engine(path)
		cli.Lock = func(time.Duration) (func(), error) { return nil, ErrBusy }
		fired := false
		in.before = func(n int) {
			if n == at {
				fired = true
				_, _ = cli.Thaw() // may collide with the step it interrupts; Enter cleans up
			}
		}
		_, err := e.Enter(25, "")
		if !fired {
			must(t, err)
			break
		}
		if !errors.Is(err, ErrAborted) {
			t.Fatalf("step %d: %v", at, err)
		}
		assertNormal(t, m, path, before)

		// The request left behind must not cancel the next Enter.
		in.before = nil
		_, err = e.Enter(25, "")
		must(t, err)
		_, err = e.Thaw()
		must(t, err)
		assertNormal(t, m, path, before)
	}
}

func TestAbortAtEveryStepOfEnter(t *testing.T) {
	for calls := 1; ; calls++ {
		m, path := newMachine(), statePath(t)
		before := m.snapshot()
		e, _ := m.engine(path)
		n := 0
		e.Abort = func() bool { n++; return n == calls }
		_, err := e.Enter(25, "")
		if n < calls {
			must(t, err)
			break
		}
		if !errors.Is(err, ErrAborted) {
			t.Fatal(err)
		}
		assertNormal(t, m, path, before)
	}
}

func TestSetDeepRacingThawWithoutLock(t *testing.T) {
	for at := 1; ; at++ {
		m, path := newMachine(), statePath(t)
		before := m.snapshot()
		e, in := m.engine(path)
		cli, _ := m.engine(path)
		cli.Lock = func(time.Duration) (func(), error) { return nil, ErrBusy }
		_, err := e.Enter(25, "")
		must(t, err)
		fired, start := false, in.n
		in.before = func(n int) {
			if n == start+at {
				fired = true
				_, err := cli.Thaw()
				must(t, err)
			}
		}
		err = e.SetDeep(true, 15)
		if !fired {
			must(t, err)
			break
		}
		if err == nil {
			t.Fatalf("step %d: SetDeep did not notice the thaw", at)
		}
		assertNormal(t, m, path, before)
	}
}

// stuckFreezer cannot resume one process, like a normal thaw after an elevated enter.
type stuckFreezer struct {
	Freezer
	pid int
}

func (s stuckFreezer) Resume(id freeze.ProcID) error {
	if id.PID == s.pid && s.Alive(id) {
		return errors.New("access denied")
	}
	return s.Freezer.Resume(id)
}

func TestLeftoversAreKeptAndNeverBlockEnter(t *testing.T) {
	m, path := newMachine(), statePath(t)
	before := m.snapshot()
	e, _ := m.engine(path)
	real := e.Freezer
	e.Freezer = stuckFreezer{real, 100}
	_, err := e.Enter(25, "")
	must(t, err)
	if _, err = e.Thaw(); !errors.Is(err, ErrIncomplete) {
		t.Fatalf("thaw: %v", err)
	}
	f, active := e.Current() // the host is alive, but this is no session
	if active || len(f.Frozen) != 1 || f.Frozen[0].PID != 100 || f.Attempts != 1 {
		t.Fatalf("leftover %v %+v", active, f)
	}
	if m.active != userPlan || len(m.plans) != 2 {
		t.Fatal("one stuck process kept the power plan from being restored")
	}

	_, err = e.Enter(25, "")
	must(t, err)
	assertComa(t, m, e)
	if m.procs[100].suspends != 1 {
		t.Fatal("the stuck process was frozen twice")
	}
	e.Freezer = real
	_, err = e.Thaw()
	must(t, err)
	assertNormal(t, m, path, before)

	// A process that exits counts as undone.
	e.Freezer = stuckFreezer{real, 100}
	_, err = e.Enter(25, "")
	must(t, err)
	if _, err = e.Thaw(); err == nil {
		t.Fatal("nothing left behind")
	}
	m.kill(100)
	healed, err := e.Recover()
	if !healed || err != nil {
		t.Fatal(healed, err)
	}
	delete(before.Procs, 100)
	assertNormal(t, m, path, before)
}

func TestGivesUpOnHopelessProcess(t *testing.T) {
	m, path := newMachine(), statePath(t)
	e, _ := m.engine(path)
	e.Freezer = stuckFreezer{e.Freezer, 100}
	_, err := e.Enter(25, "")
	must(t, err)
	for try := 1; ; try++ {
		rep, err := e.Thaw()
		if err == nil {
			if try != maxAttempts || len(rep.Warnings) == 0 {
				t.Fatalf("gave up at try %d: %+v", try, rep)
			}
			break
		}
	}
	if _, err := os.Stat(path); err == nil {
		t.Fatal("state file kept")
	}
}

func TestCorruptStateIsSetAside(t *testing.T) {
	for _, enter := range []bool{false, true} {
		m, path := newMachine(), statePath(t)
		before := m.snapshot()
		m.plans["cccccccc-0000-0000-0000-00000000dead"] = power.ComaName
		must(t, os.WriteFile(path, []byte(`{"frozen":[`), 0o600))
		e, _ := m.engine(path)
		var rep Report
		var err error
		if enter {
			rep, err = e.Enter(25, "")
			must(t, err)
			assertComa(t, m, e)
			_, err = e.Thaw()
		} else {
			rep, err = e.Thaw()
		}
		must(t, err)
		if len(rep.Warnings) == 0 {
			t.Fatal("no warning")
		}
		if b, err := os.ReadFile(path + ".bad"); err != nil || string(b) != `{"frozen":[` {
			t.Fatalf("not kept: %q %v", b, err)
		}
		assertNormal(t, m, path, before)
	}
}

func TestRebootEndsTheSession(t *testing.T) {
	m, path := newMachine(), statePath(t)
	e, _ := m.engine(path)
	_, err := e.Enter(25, "")
	must(t, err)
	m.boot = "boot-2"
	m.procs = map[int]*fakeProc{100: {ProcID: freeze.ProcID{PID: 100, Created: 77}, decision: freeze.Skip, suspends: 1}}
	m.procs[e.Self.PID] = &fakeProc{ProcID: e.Self} // even if host PID and time matched
	if _, active := e.Current(); active {
		t.Fatal("live after a reboot")
	}
	healed, err := e.Recover()
	if !healed || err != nil {
		t.Fatal(healed, err)
	}
	if m.active != userPlan || len(m.plans) != 2 || m.procs[100].suspends != 1 {
		t.Fatalf("active %s, plans %v, reused PID %+v", m.active, m.plans, m.procs[100])
	}
}

func TestOldRecordsSkipReusedPIDs(t *testing.T) {
	m, path := newMachine(), statePath(t)
	e, _ := m.engine(path)
	at := time.Now()
	e.identify = func(pid int) (freeze.ProcID, error) {
		created := at.Add(-time.Hour)
		if pid == 104 {
			created = at.Add(time.Hour)
		}
		if pid == 112 {
			return freeze.ProcID{}, freeze.ErrGone
		}
		m.procs[pid].Created = uint64(created.UnixNano()/100 + 116444736000000000)
		return m.procs[pid].ProcID, nil
	}
	m.procs[100].suspends, m.procs[104].suspends = 1, 1
	old := fmt.Sprintf(`{"originalPlan":%q,"frozen":[100,104,112],"daemonPid":4,"mode":"coma","at":%q}`, userPlan, at.Format(time.RFC3339))
	must(t, os.WriteFile(path, []byte(old), 0o600))
	rep, err := e.Thaw()
	must(t, err)
	if m.procs[100].suspends != 0 || m.procs[104].suspends != 1 || rep.Frozen != 1 {
		t.Fatalf("%+v %+v %+v", m.procs[100], m.procs[104], rep)
	}
}

func TestKeepsPlanTheUserPickedDuringComa(t *testing.T) {
	m, path := newMachine(), statePath(t)
	before := m.snapshot()
	e, _ := m.engine(path)
	_, err := e.Enter(25, "")
	must(t, err)
	m.active = balanced
	_, err = e.Thaw()
	must(t, err)
	before.Active = balanced
	assertNormal(t, m, path, before)
}

func TestLeavesProcessesAloneThatSomeoneElseSuspended(t *testing.T) {
	for _, abort := range []bool{false, true} {
		m, path := newMachine(), statePath(t)
		m.procs[104].suspends = 1
		before := m.snapshot()
		e, _ := m.engine(path)
		e.Abort = func() bool { m.mu.Lock(); defer m.mu.Unlock(); return abort && m.procs[100].suspends == 1 }
		_, err := e.Enter(25, "")
		if abort != errors.Is(err, ErrAborted) {
			t.Fatal(err)
		}
		_, err = e.Thaw()
		must(t, err)
		assertNormal(t, m, path, before)
	}
}

func TestEnterChecksProcessesAgain(t *testing.T) {
	m, path := newMachine(), statePath(t)
	e, _ := m.engine(path)
	classify := e.Classify
	e.Classify = func() ([]proc.Verdict, error) {
		vs, err := classify()
		m.kill(100)
		m.add(104, freeze.Freeze)
		m.procs[104].Created++ // PID reused between the snapshot and the freeze
		return vs, err
	}
	rep, err := e.Enter(25, "")
	must(t, err)
	if rep.Frozen != 6 || len(rep.Warnings) != 0 || m.procs[104].suspends != 0 {
		t.Fatalf("%+v %+v", rep, m.procs[104])
	}
	assertComa(t, m, e)
}

func TestEnterRefusesUnknownSelf(t *testing.T) {
	m, path := newMachine(), statePath(t)
	before := m.snapshot()
	e, _ := m.engine(path)
	e.Self.Created = 0
	if _, err := e.Enter(25, ""); err == nil {
		t.Fatal("entered")
	}
	assertNormal(t, m, path, before)
}

func TestStress(t *testing.T) {
	m, path := newMachine(), statePath(t)
	m.write = state.Write
	before := m.snapshot()
	name := fmt.Sprintf(`Local\Clamshell.Test.%d.%d`, os.Getpid(), time.Now().UnixNano())
	var wg sync.WaitGroup
	var entered, aborted, lockless sync.Map
	for worker := range 6 {
		e, _ := m.engine(path)
		lock := NamedLock(name)
		e.Lock = func(d time.Duration) (func(), error) { return lock(d) }
		impatient := *e // some thaws do not wait for the lock at all
		impatient.Lock = func(time.Duration) (func(), error) {
			if release, err := lock(0); err == nil {
				return release, nil
			}
			lockless.Store(rand.Int(), true)
			return nil, ErrBusy
		}
		wg.Go(func() {
			r := rand.New(rand.NewPCG(uint64(worker), 7))
			for i := range 40 {
				time.Sleep(time.Duration(r.IntN(3000)) * time.Microsecond)
				switch r.IntN(8) {
				case 0, 1, 2, 3:
					switch _, err := e.Enter(25, ""); {
					case err == nil:
						entered.Store([2]int{worker, i}, true)
					case errors.Is(err, ErrAborted):
						aborted.Store([2]int{worker, i}, true)
					}
				case 4:
					_, _ = e.Thaw()
				case 5:
					_, _ = impatient.Thaw()
				case 6:
					_, _ = e.Recover()
				case 7:
					_ = e.SetDeep(i%2 == 0, 15)
				}
			}
		})
	}
	wg.Wait()
	size := func(m *sync.Map) (n int) { m.Range(func(any, any) bool { n++; return true }); return n }
	t.Logf("entered %d, aborted %d, thaws without the lock %d", size(&entered), size(&aborted), size(&lockless))
	if size(&entered) == 0 || size(&aborted) == 0 {
		t.Error("the stress never raced")
	}
	e, _ := m.engine(path)
	_, err := e.Thaw()
	must(t, err)
	assertNormal(t, m, path, before)
}

// A thaw asked for while an Enter runs needs no second thaw, whether or not it got the lock.
func TestThawDuringEnterIsFinal(t *testing.T) {
	name := fmt.Sprintf(`Local\Clamshell.Test.%d.%d`, os.Getpid(), time.Now().UnixNano())
	for i := range 60 {
		m, path := newMachine(), statePath(t)
		m.write = state.Write
		before := m.snapshot()
		e, in := m.engine(path)
		cli, _ := m.engine(path)
		e.Lock, cli.Lock = NamedLock(name), NamedLock(name)
		if i%2 == 0 {
			cli.Lock = func(time.Duration) (func(), error) { return nil, ErrBusy }
		}
		started := make(chan struct{})
		in.before = func(n int) {
			if n == 1 {
				close(started)
			}
		}
		done := make(chan struct{})
		go func() { defer close(done); _, _ = e.Enter(25, "") }()
		<-started
		time.Sleep(time.Duration(rand.IntN(20)) * time.Millisecond)
		_, _ = cli.Thaw()
		<-done
		assertNormal(t, m, path, before)
	}
}

func TestNamedLock(t *testing.T) {
	name := fmt.Sprintf(`Local\Clamshell.Test.%d.%d`, os.Getpid(), time.Now().UnixNano())
	lock := NamedLock(name)
	release, err := lock(time.Second)
	must(t, err)
	if _, err := lock(20 * time.Millisecond); !errors.Is(err, ErrBusy) {
		t.Fatalf("second lock: %v", err)
	}
	time.AfterFunc(50*time.Millisecond, release) // from another goroutine
	second, err := lock(5 * time.Second)
	must(t, err)
	release() // a double release must not free the new owner's lock
	if _, err := lock(20 * time.Millisecond); !errors.Is(err, ErrBusy) {
		t.Fatalf("after a double release: %v", err)
	}
	second()

	// An owner whose thread ends without releasing leaves an abandoned mutex.
	keep, err := openMutex(name)
	must(t, err)
	defer windows.CloseHandle(keep)
	done := make(chan struct{})
	go func() {
		defer close(done)
		runtime.LockOSThread() // never unlocked, so the thread dies with the goroutine
		_, _ = windows.WaitForSingleObject(keep, windows.INFINITE)
	}()
	<-done
	third, err := lock(5 * time.Second)
	must(t, err)
	third()
}

func TestBootID(t *testing.T) {
	first := bootID()
	ticks, err := strconv.ParseInt(first, 10, 64)
	must(t, err)
	up := time.Since(filetime(uint64(ticks)))
	if diff := up - windows.DurationSinceBoot(); diff.Abs() > time.Hour {
		t.Errorf("boot time is %v away from uptime", diff)
	}
	time.Sleep(20 * time.Millisecond)
	if bootID() != first {
		t.Error("boot id changed")
	}
}

// The only test that builds the real engine. It must never do more than read.
func TestNewOnlyReads(t *testing.T) {
	e := New(statePath(t), proc.Rules{})
	if e.Self.PID != os.Getpid() || e.Self.Created == 0 || e.Boot() == "" {
		t.Fatalf("identity %+v boot %q", e.Self, e.Boot())
	}
	if f, active := e.Current(); active || f.OriginalPlan != "" {
		t.Fatalf("%v %+v", active, f)
	}
	must(t, state.Write(e.Path, state.File{Host: e.Self, Boot: e.Boot()}))
	if _, active := e.Current(); !active {
		t.Fatal("our own live process does not count as a host")
	}
}

// BenchmarkEnter measures the engine and its disk writes for 100 processes, without Windows calls.
func BenchmarkEnter(b *testing.B) {
	m := newMachine()
	m.write = state.Write
	for i := range 100 {
		m.add(1000+4*i, freeze.Freeze)
	}
	path := filepath.Join(b.TempDir(), "state.json")
	e, _ := m.engine(path)
	for b.Loop() {
		if _, err := e.Enter(25, ""); err != nil {
			b.Fatal(err)
		}
		b.StopTimer()
		if _, err := e.Thaw(); err != nil {
			b.Fatal(err)
		}
		b.StartTimer()
	}
}

type sleepy struct{ Power }

func (sleepy) TuneComa(string, int) error { return fmt.Errorf("denied: %w", power.ErrCannotStayAwake) }

func TestNoComaThatWouldFallAsleep(t *testing.T) {
	m, path := newMachine(), statePath(t)
	before := m.snapshot()
	e, _ := m.engine(path)
	e.Power = sleepy{e.Power}
	if _, err := e.Enter(25, "lid"); !errors.Is(err, power.ErrCannotStayAwake) {
		t.Fatalf("enter: %v", err)
	}
	if after := m.snapshot(); !reflect.DeepEqual(before, after) {
		t.Fatalf("not undone:\n%+v\n%+v", before, after)
	}
}
