package session

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sync"
	"testing"
	"time"

	"clamshell/core/freeze"
	"clamshell/core/power"
	"clamshell/core/proc"
	"clamshell/core/state"
)

const (
	balanced = "381b4222-f694-41f0-9685-ff5bb260df2e"
	userPlan = "11111111-0000-0000-0000-000000000000"
)

type fakeProc struct {
	freeze.ProcID
	decision freeze.Decision
	suspends int
	priority uint32
	affinity uint64
}

// machine is one computer shared by several engines ("processes").
type machine struct {
	mu     sync.Mutex
	plans  map[string]string // GUID to name
	active string
	procs  map[int]*fakeProc
	clones int
	hosts  int
	boot   string
	write  func(path string, f state.File) error
}

// quickWrite skips the fsync, which would dominate thousands of single-threaded runs.
func quickWrite(path string, f state.File) error {
	b, err := json.Marshal(f)
	if err != nil {
		return err
	}
	return os.WriteFile(path, b, 0o600)
}

func newMachine() *machine {
	m := &machine{
		plans:  map[string]string{balanced: "Balanced", userPlan: "Mine"},
		active: userPlan,
		procs:  map[int]*fakeProc{},
		boot:   "boot-1",
		write:  quickWrite,
	}
	for i := range 16 { // enough for two journal batches
		d := []freeze.Decision{freeze.Freeze, freeze.Freeze, freeze.Throttle, freeze.Skip}[i%4]
		m.add(100+4*i, d)
	}
	return m
}

func (m *machine) add(pid int, d freeze.Decision) {
	id := freeze.ProcID{PID: pid, Created: uint64(1000 + pid), Name: fmt.Sprintf("app%d.exe", pid)}
	m.procs[pid] = &fakeProc{ProcID: id, decision: d, priority: 0x8000, affinity: 0xf0}
}

type snapshot struct {
	Plans  map[string]string
	Active string
	Procs  map[int]fakeProc
}

func (m *machine) snapshot() snapshot {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := snapshot{Plans: map[string]string{}, Active: m.active, Procs: map[int]fakeProc{}}
	for g, n := range m.plans {
		s.Plans[g] = n
	}
	for pid, p := range m.procs {
		if p.decision != "" { // hosts come and go
			s.Procs[pid] = *p
		}
	}
	return s
}

func (m *machine) kill(pid int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.procs, pid)
}

type fault int

const (
	noFault fault = iota
	failBefore
	failAfter
	panicBefore
	panicAfter
	crashBefore // the process dies: nothing after this point runs, not even deferred calls
	crashAfter
)

// injector counts the steps of one engine and breaks one of them.
type injector struct {
	mu      sync.Mutex
	n, at   int
	kind    fault
	hit     string
	crashed chan struct{}
	before  func(n int)
}

var errInjected = errors.New("injected")

// step runs one external call. undone says a failing call leaves no effect (the contract of
// Suspend and ApplyThrottle), so there is no "failed after doing it".
func (in *injector) step(op string, undone bool, do func() error) error {
	in.mu.Lock()
	in.n++
	kind := noFault
	if in.n == in.at {
		kind, in.hit = in.kind, op
	}
	n, before := in.n, in.before
	in.mu.Unlock()
	if before != nil {
		before(n)
	}
	switch {
	case kind == failBefore || kind == failAfter && undone:
		return errInjected
	case kind == panicBefore:
		panic("injected")
	case kind == crashBefore:
		close(in.crashed)
		select {}
	}
	err := do()
	switch kind {
	case failAfter:
		return errInjected
	case panicAfter:
		panic("injected")
	case crashAfter:
		close(in.crashed)
		select {}
	}
	return err
}

type fake struct {
	*machine
	in *injector
}

func (f fake) do(op string, undone bool, do func() error) error {
	return f.in.step(op, undone, func() error {
		f.mu.Lock()
		defer f.mu.Unlock()
		return do()
	})
}

func (f fake) list() (plans []power.Plan) {
	for g, n := range f.plans {
		plans = append(plans, power.Plan{GUID: g, Name: n, Active: g == f.active})
	}
	slices.SortFunc(plans, func(a, b power.Plan) int { return slices.Compare([]byte(a.GUID), []byte(b.GUID)) })
	return plans
}

func (f fake) isComa(g string) bool { return power.IsComa(power.Plan{GUID: g, Name: f.plans[g]}) }

func (f fake) List() (plans []power.Plan, err error) {
	err = f.do("List", false, func() error { plans = f.list(); return nil })
	return plans, err
}

func (f fake) ActiveGUID() (g string, err error) {
	err = f.do("ActiveGUID", false, func() error { g = f.active; return nil })
	return g, err
}

func (f fake) Clone(src, name string) (g string, err error) {
	err = f.do("Clone", false, func() error {
		if f.plans[src] == "" {
			return errors.New("no such plan")
		}
		f.clones++
		g = fmt.Sprintf("cccccccc-0000-0000-0000-%012d", f.clones)
		f.plans[g] = name
		return nil
	})
	return g, err
}

func (f fake) Activate(g string) error {
	return f.do("Activate", false, func() error {
		if f.plans[g] == "" {
			return errors.New("no such plan")
		}
		f.active = g
		return nil
	})
}

func (f fake) Delete(g string) error {
	return f.do("Delete", false, func() error {
		if g == f.active || f.plans[g] != "" && !f.isComa(g) {
			return errors.New("refused")
		}
		delete(f.plans, g)
		return nil
	})
}

func (f fake) onlyComa(op, g string) error {
	return f.do(op, false, func() error {
		if !f.isComa(g) {
			return errors.New("refused")
		}
		return nil
	})
}

func (f fake) TuneComa(g string, _ int) error  { return f.onlyComa("TuneComa", g) }
func (f fake) SetCPUMax(g string, _ int) error { return f.onlyComa("SetCPUMax", g) }

func (f fake) Heal(preferred string) (changed bool, err error) {
	err = f.do("Heal", false, func() error {
		if f.isComa(f.active) {
			f.active = power.PickOriginal(f.list(), preferred)
			changed = true
		}
		for g := range f.plans {
			if f.isComa(g) {
				delete(f.plans, g)
				changed = true
			}
		}
		return nil
	})
	return changed, err
}

func (f fake) find(id freeze.ProcID) *fakeProc {
	if p := f.procs[id.PID]; p != nil && (id.Created == 0 || p.Created == id.Created) {
		return p
	}
	return nil
}

func (f fake) Alive(id freeze.ProcID) (ok bool) {
	_ = f.do("Alive", false, func() error { ok = f.find(id) != nil; return nil })
	return ok
}

func (f fake) Suspend(id freeze.ProcID) error {
	return f.do("Suspend", true, func() error {
		p := f.find(id)
		switch {
		case p == nil:
			return freeze.ErrGone
		case p.suspends > 0:
			return freeze.ErrAlreadySuspended
		}
		p.suspends++
		return nil
	})
}

func (f fake) Resume(id freeze.ProcID) error {
	return f.do("Resume", false, func() error {
		if p := f.find(id); p != nil {
			p.suspends = 0
		}
		return nil
	})
}

func (f fake) Capture(id freeze.ProcID) (t freeze.Throttled, err error) {
	err = f.do("Capture", false, func() error {
		p := f.find(id)
		if p == nil {
			return freeze.ErrGone
		}
		t = freeze.Throttled{ProcID: p.ProcID, Priority: p.priority, Affinity: p.affinity}
		return nil
	})
	return t, err
}

func (f fake) ApplyThrottle(t freeze.Throttled) error {
	return f.do("ApplyThrottle", true, func() error {
		p := f.find(t.ProcID)
		if p == nil {
			return freeze.ErrGone
		}
		p.priority, p.affinity = 0x40, 1
		return nil
	})
}

func (f fake) Unthrottle(t freeze.Throttled) error {
	return f.do("Unthrottle", false, func() error {
		if p := f.find(t.ProcID); p != nil {
			p.priority, p.affinity = t.Priority, t.Affinity
		}
		return nil
	})
}

// engine starts a new process on the machine.
func (m *machine) engine(path string) (*Engine, *injector) {
	m.mu.Lock()
	m.hosts++
	self := freeze.ProcID{PID: 5000 + 4*m.hosts, Created: uint64(m.hosts)}
	m.procs[self.PID] = &fakeProc{ProcID: self}
	m.mu.Unlock()

	in := &injector{crashed: make(chan struct{})}
	f := fake{m, in}
	return &Engine{
		Path:    path,
		Power:   f,
		Freezer: f,
		Classify: func() (vs []proc.Verdict, err error) {
			err = f.do("Classify", false, func() error {
				for _, p := range m.procs {
					if p.decision != "" {
						vs = append(vs, proc.Verdict{Info: proc.Info{PID: p.PID, Name: p.Name, Created: p.Created}, Decision: p.decision})
					}
				}
				slices.SortFunc(vs, func(a, b proc.Verdict) int { return a.PID - b.PID })
				return nil
			})
			return vs, err
		},
		Boot: func() string { m.mu.Lock(); defer m.mu.Unlock(); return m.boot },
		Now:  time.Now,
		Self: self,
		Lock: func(time.Duration) (func(), error) { return func() {}, nil },
		write: func(p string, s state.File) error {
			return in.step("write", false, func() error { return m.write(p, s) })
		},
		sleep: func(time.Duration) {},
	}, in
}

func statePath(t *testing.T) string { return filepath.Join(t.TempDir(), "state.json") }

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func assertNormal(t *testing.T, m *machine, path string, want snapshot) {
	t.Helper()
	if got := m.snapshot(); !reflect.DeepEqual(got, want) {
		t.Fatalf("machine differs\n got %+v\nwant %+v", got, want)
	}
	if f, err := state.Read(path); err == nil {
		t.Fatalf("state file left behind: %+v", f)
	}
}

// assertComa checks that a finished Enter covers every process and recorded a sane plan.
func assertComa(t *testing.T, m *machine, e *Engine) {
	t.Helper()
	f, active := e.Current()
	if !active || f.OriginalPlan != userPlan || f.ComaPlan == "" {
		t.Fatalf("not a live session: %v %+v", active, f)
	}
	s := m.snapshot()
	if s.Active != f.ComaPlan {
		t.Fatalf("active plan is %s", s.Active)
	}
	recorded := map[int]bool{}
	for _, id := range f.Frozen {
		recorded[id.PID] = true
	}
	for _, id := range f.Throttled {
		recorded[id.PID] = true
	}
	for pid, p := range s.Procs {
		if touched := p.suspends > 0 || p.affinity == 1; touched != recorded[pid] {
			t.Fatalf("process %d: touched %v, recorded %v", pid, touched, recorded[pid])
		}
	}
}
