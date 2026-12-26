package auto

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

type fakePlan struct {
	ac, dc uint32
	coma   bool
}

// fakePower also acts as the fault injector: every call that changes something,
// here or on disk, goes through step.
type fakePower struct {
	active string
	plans  map[string]*fakePlan

	n, crashAt int
	after      bool // crash after the change instead of before it
	fail       map[string]error
	writes     int
}

type crash struct{}

func (f *fakePower) step(change func() error) error {
	f.n++
	if f.n == f.crashAt && !f.after {
		panic(crash{})
	}
	err := change()
	if f.n == f.crashAt {
		panic(crash{})
	}
	return err
}

func (f *fakePower) ActiveGUID() (string, error) { return f.active, f.fail["active"] }

func (f *fakePower) Lookup(g string) (bool, bool, error) {
	p := f.plans[g]
	return p != nil, p != nil && p.coma, f.fail["lookup"]
}

func (f *fakePower) LidAction(g string) (uint32, uint32, error) {
	p := f.plans[g]
	if p == nil {
		return 0, 0, errors.New("no such plan")
	}
	return p.ac, p.dc, f.fail["read"]
}

func (f *fakePower) SetLidAction(g string, ac, dc uint32) error {
	return f.step(func() error {
		if err := f.fail["set "+g]; err != nil {
			return err
		}
		p := f.plans[g]
		if p == nil {
			return errors.New("no such plan")
		}
		if p.coma {
			return errors.New("touched a Coma plan")
		}
		p.ac, p.dc = ac, dc
		f.writes++
		return nil
	})
}

func newFake() *fakePower {
	return &fakePower{active: "A", fail: map[string]error{}, plans: map[string]*fakePlan{
		"A": {ac: 0, dc: LidSleep}, "B": {ac: LidSleep, dc: LidHibernate}, "N": {ac: LidShutdown, dc: LidNothing},
		"C": {coma: true},
	}}
}

// fresh is a new process looking at the same disk and power settings.
func fresh(path string, f *fakePower) *Armer {
	a := &Armer{Path: path, Power: f}
	a.write = func(p string, b []byte) error { return f.step(func() error { return writeDurable(p, b) }) }
	a.remove = func(p string) error { return f.step(func() error { return os.Remove(p) }) }
	return a
}

func setup(t *testing.T) (*Armer, *fakePower) {
	f := newFake()
	return fresh(filepath.Join(t.TempDir(), "data", "armed.json"), f), f
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func wantPlan(t *testing.T, f *fakePower, g string, ac, dc uint32) {
	t.Helper()
	if p := f.plans[g]; p.ac != ac || p.dc != dc {
		t.Fatalf("plan %s: ac=%d dc=%d, want ac=%d dc=%d", g, p.ac, p.dc, ac, dc)
	}
}

func wantGone(t *testing.T, a *Armer) {
	t.Helper()
	if _, err := os.Stat(a.Path); !os.IsNotExist(err) {
		t.Fatalf("armed file should be gone: %v", err)
	}
}

func TestArmAndDisarm(t *testing.T) {
	a, f := setup(t)
	must(t, a.Disarm()) // nothing armed, no file
	must(t, a.Sync(true))
	wantPlan(t, f, "A", 0, 0)
	if h, ok := a.Held(); !ok || h != (Armed{"A", 0, LidSleep}) {
		t.Fatalf("held = %+v %v", h, ok)
	}
	steps := f.n
	must(t, a.Sync(true))
	if f.n != steps {
		t.Fatal("a repeated Sync must not write anything")
	}
	must(t, a.Sync(false))
	wantPlan(t, f, "A", 0, LidSleep)
	wantGone(t, a)
	if _, ok := a.Held(); ok {
		t.Fatal("nothing should be held")
	}
}

func TestRecordIsOnDiskBeforeTheChange(t *testing.T) {
	a, f := setup(t)
	f.crashAt = 2 // step 1 writes the file, step 2 changes the plan
	runUntilCrash(func() { _ = a.Sync(true) })
	var got armedFile
	b, err := os.ReadFile(a.Path)
	must(t, err)
	must(t, json.Unmarshal(b, &got))
	if len(got.Armed) != 1 || got.Armed[0] != (Armed{"A", 0, LidSleep}) {
		t.Fatalf("record = %+v", got)
	}
	wantPlan(t, f, "A", 0, LidSleep)
}

func TestFollowsPlanSwitch(t *testing.T) {
	a, f := setup(t)
	must(t, a.Sync(true))
	f.active = "B"
	must(t, a.Sync(true))
	wantPlan(t, f, "A", 0, LidSleep)
	wantPlan(t, f, "B", LidSleep, 0)
	f.active = "N" // the user's own "do nothing"
	must(t, a.Sync(true))
	wantPlan(t, f, "B", LidSleep, LidHibernate)
	wantGone(t, a)
	if _, ok := a.Held(); ok {
		t.Fatal("the user's own choice is not something we hold")
	}
	must(t, a.Disarm())
	wantPlan(t, f, "N", LidShutdown, 0)
}

func TestComaPlanIsLeftAlone(t *testing.T) {
	a, f := setup(t)
	must(t, a.Sync(true))
	f.active = "C"
	must(t, a.Sync(true))
	wantPlan(t, f, "A", 0, 0) // stays armed for the thaw
	if _, ok := a.Held(); ok {
		t.Fatal("not held while Coma is active")
	}
	must(t, a.Sync(false))
	wantPlan(t, f, "A", 0, LidSleep)
	wantPlan(t, f, "C", 0, 0)
	wantGone(t, a)
}

func TestDeletedPlanIsForgotten(t *testing.T) {
	a, f := setup(t)
	must(t, a.Sync(true))
	delete(f.plans, "A")
	f.active = "B"
	must(t, a.Sync(true))
	must(t, a.Disarm())
	wantPlan(t, f, "B", LidSleep, LidHibernate)
	wantGone(t, a)
}

func TestUserChangeWhileArmedWins(t *testing.T) {
	t.Run("then disarm", func(t *testing.T) {
		a, f := setup(t)
		must(t, a.Sync(true))
		*f.plans["A"] = fakePlan{ac: LidHibernate, dc: LidShutdown}
		must(t, a.Disarm())
		wantPlan(t, f, "A", LidHibernate, LidShutdown)
		wantGone(t, a)
	})
	t.Run("then sync", func(t *testing.T) {
		a, f := setup(t)
		must(t, a.Sync(true))
		*f.plans["A"] = fakePlan{ac: LidHibernate, dc: LidShutdown}
		must(t, a.Sync(true))
		wantPlan(t, f, "A", LidHibernate, 0)
		must(t, a.Disarm())
		wantPlan(t, f, "A", LidHibernate, LidShutdown)
	})
	t.Run("plugged-in action only", func(t *testing.T) {
		a, f := setup(t)
		must(t, a.Sync(true))
		f.plans["A"].ac = LidShutdown
		must(t, a.Disarm())
		wantPlan(t, f, "A", LidShutdown, LidSleep)
	})
}

func TestMissingFileNeverInventsAnOriginal(t *testing.T) {
	a, f := setup(t)
	must(t, a.Sync(true))
	must(t, os.Remove(a.Path))
	must(t, a.Sync(true))
	wantGone(t, a) // our own 0 was not recorded as the original
	must(t, a.Disarm())
	wantPlan(t, f, "A", 0, 0)
}

func TestCorruptFile(t *testing.T) {
	for name, content := range map[string]string{
		"empty": "", "zeroes": "\x00\x00\x00", "half": `{"version":1,"armed":[{"pl`, "null": "null",
		"own zero": `{"armed":[{"plan":"A","ac":0,"dc":0}]}`, "bad action": `{"armed":[{"plan":"A","ac":0,"dc":77}]}`,
	} {
		t.Run(name, func(t *testing.T) {
			a, f := setup(t)
			must(t, a.Sync(true))
			must(t, os.WriteFile(a.Path, []byte(content), 0o644))
			f.active = "C"
			if a.Disarm() == nil {
				t.Fatal("must keep the evidence until the user's plan is back")
			}
			f.active = "A"
			must(t, a.Sync(true))
			wantPlan(t, f, "A", 0, 0)
			must(t, a.Disarm())
			wantPlan(t, f, "A", 0, LidSleep) // Windows default
			wantGone(t, a)
		})
	}
	t.Run("nothing was held", func(t *testing.T) {
		a, f := setup(t)
		must(t, os.MkdirAll(filepath.Dir(a.Path), 0o755))
		must(t, os.WriteFile(a.Path, []byte("junk"), 0o644))
		f.active = "B"
		must(t, a.Disarm())
		wantPlan(t, f, "B", LidSleep, LidHibernate)
		wantGone(t, a)
	})
}

func TestErrorsKeepTheRecord(t *testing.T) {
	a, f := setup(t)
	must(t, a.Sync(true))
	f.active = "B"
	f.fail["set A"] = errors.New("denied")
	if a.Sync(true) == nil {
		t.Fatal("want an error")
	}
	wantPlan(t, f, "B", LidSleep, 0) // the new plan is armed regardless
	if a.Disarm() == nil {
		t.Fatal("want an error")
	}
	wantPlan(t, f, "B", LidSleep, LidHibernate)
	delete(f.fail, "set A")
	must(t, fresh(a.Path, f).Disarm())
	wantPlan(t, f, "A", 0, LidSleep)
	wantGone(t, a)
}

func TestNothingChangesWhenTheRecordCannotBeWritten(t *testing.T) {
	a, f := setup(t)
	a.write = func(string, []byte) error { return errors.New("disk full") }
	if a.Sync(true) == nil {
		t.Fatal("want an error")
	}
	wantPlan(t, f, "A", 0, LidSleep)
}

func runUntilCrash(run func()) (crashed bool) {
	defer func() {
		if r := recover(); r != nil {
			if _, ok := r.(crash); !ok {
				panic(r)
			}
			crashed = true
		}
	}()
	run()
	return false
}

// TestCrashAtEveryStep kills the process before and after every single change,
// then checks that a fresh process puts back exactly what the user had.
func TestCrashAtEveryStep(t *testing.T) {
	scenarios := map[string]func(a *Armer, f *fakePower){
		"arm":          func(a *Armer, f *fakePower) { _ = a.Sync(true) },
		"arm, disarm":  func(a *Armer, f *fakePower) { _ = a.Sync(true); _ = a.Disarm() },
		"switch plans": func(a *Armer, f *fakePower) { _ = a.Sync(true); f.active = "B"; _ = a.Sync(true); _ = a.Disarm() },
		"switch, back": func(a *Armer, f *fakePower) {
			_ = a.Sync(true)
			f.active = "B"
			_ = a.Sync(true)
			f.active = "A"
			_ = a.Sync(true)
		},
		"through coma":  func(a *Armer, f *fakePower) { _ = a.Sync(true); f.active = "C"; _ = a.Sync(true); _ = a.Disarm() },
		"rearm quickly": func(a *Armer, f *fakePower) { _ = a.Sync(true); _ = a.Sync(false); _ = a.Sync(true) },
	}
	for name, run := range scenarios {
		for _, after := range []bool{false, true} {
			for _, syncFirst := range []bool{false, true} {
				for at := 1; ; at++ {
					a, f := setup(t)
					f.crashAt, f.after = at, after
					if !runUntilCrash(func() { run(a, f) }) {
						if at < 3 {
							t.Fatalf("%s: only %d steps, is the injector wired up?", name, at-1)
						}
						break
					}
					f.crashAt = 0
					where := fmt.Sprintf("%s, crash at step %d (after=%v, sync first=%v)", name, at, after, syncFirst)
					// A restarted host may arm again before anything disarms.
					if syncFirst {
						if err := fresh(a.Path, f).Sync(true); err != nil {
							t.Fatalf("%s: sync: %v", where, err)
						}
					}
					// The recovery itself may die too, at any of its steps.
					for again := 1; ; again++ {
						f.n, f.crashAt = 0, again
						if !runUntilCrash(func() {
							if err := fresh(a.Path, f).Disarm(); err != nil {
								t.Fatalf("%s: disarm: %v", where, err)
							}
						}) {
							break
						}
					}
					if a, b := *f.plans["A"], *f.plans["B"]; a != *newFake().plans["A"] || b != *newFake().plans["B"] {
						t.Fatalf("%s: A=%+v B=%+v", where, a, b)
					}
					wantGone(t, a)
				}
			}
		}
	}
}

func TestLeftoverTempFileIsHarmless(t *testing.T) {
	a, f := setup(t)
	must(t, os.MkdirAll(filepath.Dir(a.Path), 0o755))
	must(t, os.WriteFile(a.Path+".tmp", []byte(`{"armed":[{"pl`), 0o644))
	must(t, a.Sync(true))
	must(t, a.Disarm())
	wantPlan(t, f, "A", 0, LidSleep)
	if files, _ := os.ReadDir(filepath.Dir(a.Path)); len(files) != 0 {
		t.Fatalf("left behind: %v", files)
	}
}

// After a power cut both the host and `coma thaw` start at login and use the same file.
func TestTwoProcessesKeepTheUsersSetting(t *testing.T) {
	a, f := setup(t)
	gate := make(chan struct{}, 1)
	lock := func(time.Duration) (func(), error) {
		gate <- struct{}{}
		return func() { <-gate }, nil
	}
	host, thaw := fresh(a.Path, f), fresh(a.Path, f)
	host.Lock, thaw.Lock = lock, lock
	must(t, host.Sync(true))
	synced := make(chan error, 1)
	remove := thaw.remove
	thaw.remove = func(p string) error { // the plan is restored, its record is still there
		go func() { synced <- host.Sync(true) }()
		time.Sleep(50 * time.Millisecond)
		return remove(p)
	}
	must(t, thaw.Disarm())
	must(t, <-synced)
	must(t, host.Disarm())
	ac, dc, err := f.LidAction(f.active)
	must(t, err)
	if want := newFake(); dc != want.plans[want.active].dc {
		t.Fatalf("lid action is %d/%d, the user had %d", ac, dc, want.plans[want.active].dc)
	}
}
