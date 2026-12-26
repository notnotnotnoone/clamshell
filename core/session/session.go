// Package session enters and leaves Coma so that every step can be undone by any later process.
//
// Every change is recorded in the state file before it is made. Whatever stops an Enter (an error,
// a panic, a kill, a reboot), Thaw or Recover in any process returns the machine to normal.
package session

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"time"

	"golang.org/x/sys/windows"

	"clamshell/core/freeze"
	"clamshell/core/power"
	"clamshell/core/proc"
	"clamshell/core/state"
)

const (
	ModeComa    = "coma"
	ModeDeep    = "deep-coma"
	ModeThawing = "thawing" // a thaw left something behind; the next Thaw, Recover or Enter retries

	lockWait     = 5 * time.Second
	journalBatch = 8 // records saved per disk write, always before the first of them is acted on
	undoTries    = 3
	maxAttempts  = 10 // thaws after which a process that cannot be restored is dropped
)

var (
	ErrActive     = errors.New("already in coma mode")
	ErrNotActive  = errors.New("not in coma mode")
	ErrAborted    = errors.New("enter was cancelled by a thaw")
	ErrIncomplete = errors.New("thaw is incomplete, run it again")
)

// Freezer is the part of core/freeze the engine needs.
type Freezer interface {
	Suspend(id freeze.ProcID) error
	Resume(id freeze.ProcID) error
	Capture(id freeze.ProcID) (freeze.Throttled, error)
	ApplyThrottle(t freeze.Throttled) error
	Unthrottle(t freeze.Throttled) error
	Alive(id freeze.ProcID) bool
}

type realFreezer struct{}

func (realFreezer) Suspend(id freeze.ProcID) error                     { return freeze.Suspend(id) }
func (realFreezer) Resume(id freeze.ProcID) error                      { return freeze.Resume(id) }
func (realFreezer) Capture(id freeze.ProcID) (freeze.Throttled, error) { return freeze.Capture(id) }
func (realFreezer) ApplyThrottle(t freeze.Throttled) error             { return freeze.ApplyThrottle(t) }
func (realFreezer) Unthrottle(t freeze.Throttled) error                { return freeze.Unthrottle(t) }
func (realFreezer) Alive(id freeze.ProcID) bool                        { return freeze.Alive(id) }

// Engine enters and leaves Coma. Its methods are safe to call from several goroutines and processes.
type Engine struct {
	Path     string
	Power    Power
	Freezer  Freezer
	Classify func() ([]proc.Verdict, error)
	Boot     func() string
	Now      func() time.Time
	Self     freeze.ProcID
	Lock     func(timeout time.Duration) (release func(), err error)

	// Abort is optional. Enter asks it before every step and, once it returns true, undoes
	// everything and returns ErrAborted. Calling Thaw from any goroutine or process stops a
	// running Enter without it; use it when the host knows sooner, for example from the lid.
	Abort func() bool

	identify func(pid int) (freeze.ProcID, error)
	write    func(path string, f state.File) error
	sleep    func(time.Duration)
}

// New returns an engine that acts on this machine.
func New(path string, rules proc.Rules) *Engine {
	self, _ := freeze.Identify(os.Getpid()) // Enter refuses to run without it
	return &Engine{
		Path:    path,
		Power:   realPower{},
		Freezer: realFreezer{},
		Classify: func() ([]proc.Verdict, error) {
			procs, err := proc.List()
			if err != nil {
				return nil, err
			}
			return proc.Classify(procs, os.Getpid(), rules), nil
		},
		Boot:     bootID,
		Now:      time.Now,
		Self:     self,
		Lock:     NamedLock(LockName),
		identify: freeze.Identify,
		write:    state.Write,
		sleep:    time.Sleep,
	}
}

// Report says what one call did. Warnings are problems that did not stop it.
type Report struct {
	Frozen, Throttled int
	Warnings          []string
}

func (r *Report) warn(format string, args ...any) {
	r.Warnings = append(r.Warnings, fmt.Sprintf(format, args...))
}

func (e *Engine) request() thawRequest { return thawRequest{e.Path + ".thaw"} }

// Enter puts the machine in Coma with Self as the host. On any error, including ErrAborted and a
// panic, everything is undone before it returns. It returns ErrActive while a session is live.
func (e *Engine) Enter(cpuMax int, trigger string) (rep Report, err error) {
	if e.Self.PID == 0 || e.Self.Created == 0 {
		return rep, errors.New("cannot identify this process, so nobody could tell a dead session from a live one")
	}
	seen := e.request().current()
	release, err := e.Lock(lockWait)
	if err != nil {
		return rep, err
	}
	defer release()

	var f state.File
	started := false
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("enter panicked: %v", r)
		}
		if err == nil || !started {
			return
		}
		if !errors.Is(err, ErrAborted) && e.request().newSince(seen) {
			err = errors.Join(ErrAborted, err) // the thaw took the plan away under our feet
		}
		_, undone, undoErr := e.undo(f)
		rep = Report{Warnings: append(rep.Warnings, undone.Warnings...)}
		err = errors.Join(err, undoErr)
	}()

	left, err := e.clearStale(&rep)
	if err != nil {
		return rep, err
	}
	original, err := e.originalPlan(left.OriginalPlan)
	if err != nil {
		return rep, err
	}
	f = state.File{
		OriginalPlan: original,
		Frozen:       left.Frozen, // still stuck from last time: keep their records, do not freeze them twice
		Throttled:    left.Throttled,
		Attempts:     left.Attempts,
		Host:         e.Self,
		Boot:         e.Boot(),
		Mode:         ModeComa,
		At:           e.Now().Format(time.RFC3339),
		Trigger:      trigger,
	}
	started = true
	cancelled := func() error {
		if e.request().newSince(seen) || (e.Abort != nil && e.Abort()) {
			return ErrAborted
		}
		return nil
	}
	if err := e.enterPlan(&f, cpuMax, &rep, cancelled); err != nil {
		return rep, err
	}
	if err := e.slowProcesses(&f, &rep, cancelled); err != nil {
		return rep, err
	}
	rep.Frozen, rep.Throttled = len(f.Frozen), len(f.Throttled)
	return rep, nil
}

// clearStale thaws what a dead session left behind and returns the records it could not undo.
func (e *Engine) clearStale(rep *Report) (state.File, error) {
	f, err := state.Read(e.Path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return state.File{}, nil
	case err != nil && !errors.Is(err, state.ErrCorrupt):
		return state.File{}, err // it may name frozen processes, so it must not be overwritten
	case err == nil && e.isLive(f):
		return state.File{}, ErrActive
	}
	left, undone, err := e.thawFile()
	rep.Warnings = append(rep.Warnings, undone.Warnings...)
	if err != nil {
		rep.warn("old session: %v", err)
	}
	return left, nil
}

func (e *Engine) enterPlan(f *state.File, cpuMax int, rep *Report, cancelled func() error) error {
	// The clone has no GUID to record yet, but a thaw finds it by name. This also fails early,
	// with nothing to undo, when the state cannot be saved.
	if err := e.save(*f); err != nil {
		return err
	}
	clone, err := e.Power.Clone(f.OriginalPlan, power.ComaName)
	if err != nil {
		return fmt.Errorf("clone power plan: %w", err)
	}
	f.ComaPlan = clone
	if err := e.save(*f); err != nil {
		return err
	}
	if err := e.Power.TuneComa(clone, cpuMax); errors.Is(err, power.ErrCannotStayAwake) {
		return fmt.Errorf("tune Coma plan: %w", err) // the agent would stop minutes later
	} else if err != nil {
		rep.warn("tune Coma plan: %v", err)
	}
	if err := cancelled(); err != nil {
		return err
	}
	if err := e.Power.Activate(clone); err != nil {
		return fmt.Errorf("activate Coma plan: %w", err)
	}
	return nil
}

func (e *Engine) slowProcesses(f *state.File, rep *Report, cancelled func() error) error {
	verdicts, err := e.Classify()
	if err != nil {
		return fmt.Errorf("list processes: %w", err)
	}
	known := map[int]bool{e.Self.PID: true}
	for _, id := range f.Frozen {
		known[id.PID] = true
	}
	for _, t := range f.Throttled {
		known[t.PID] = true
	}
	var todo []proc.Verdict
	for _, v := range verdicts {
		if (v.Decision == freeze.Freeze || v.Decision == freeze.Throttle) && !known[v.PID] {
			known[v.PID] = true
			todo = append(todo, v)
		}
	}
	for batch := range slices.Chunk(todo, journalBatch) {
		if err := e.slowBatch(f, batch, rep, cancelled); err != nil {
			return err
		}
	}
	// Drops the records of processes that turned out to be left alone.
	if err := e.save(*f); err != nil {
		return err
	}
	return cancelled()
}

func (e *Engine) slowBatch(f *state.File, batch []proc.Verdict, rep *Report, cancelled func() error) error {
	var frozen []freeze.ProcID
	var throttled []freeze.Throttled
	for _, v := range batch {
		id := freeze.ProcID{PID: v.PID, Created: v.Created, Name: v.Name}
		if v.Decision == freeze.Freeze {
			frozen = append(frozen, id)
			continue
		}
		t, err := e.Freezer.Capture(id)
		if err != nil {
			e.skipped(rep, id, err)
			continue
		}
		throttled = append(throttled, t)
	}
	// From here on f covers the whole batch, so a rollback does too.
	f.Frozen = append(f.Frozen, frozen...)
	f.Throttled = append(f.Throttled, throttled...)
	if err := e.save(*f); err != nil {
		return err
	}

	// Whatever ends this early, a rollback must not resume what we never suspended: a debugger or
	// Windows may be the one holding it.
	untouched := map[int]bool{}
	for _, v := range batch {
		untouched[v.PID] = true
	}
	defer func() {
		f.Frozen = slices.DeleteFunc(f.Frozen, func(id freeze.ProcID) bool { return untouched[id.PID] })
		f.Throttled = slices.DeleteFunc(f.Throttled, func(t freeze.Throttled) bool { return untouched[t.PID] })
	}()
	act := func(id freeze.ProcID, do func() error) error {
		if err := cancelled(); err != nil {
			return err
		}
		if !e.Freezer.Alive(id) {
			return nil
		}
		untouched[id.PID] = false
		if err := do(); err != nil {
			untouched[id.PID] = true
			e.skipped(rep, id, err)
		}
		return nil
	}
	for _, id := range frozen {
		if err := act(id, func() error { return e.Freezer.Suspend(id) }); err != nil {
			return err
		}
	}
	for _, t := range throttled {
		if err := act(t.ProcID, func() error { return e.Freezer.ApplyThrottle(t) }); err != nil {
			return err
		}
	}
	return nil
}

func (e *Engine) skipped(rep *Report, id freeze.ProcID, err error) {
	if !errors.Is(err, freeze.ErrGone) {
		rep.warn("left %s (%d) alone: %v", id.Name, id.PID, err)
	}
}

// Thaw undoes a session from any process and stops an Enter that is still running. With no usable
// state file it still leaves and deletes every Coma plan. It keeps going past errors; ErrIncomplete
// means the state file still lists what is left, and calling Thaw again retries exactly that.
func (e *Engine) Thaw() (Report, error) {
	id := e.request().announce()
	release, lockErr := e.Lock(lockWait)
	if lockErr != nil {
		// The holder hangs. Thawing without the lock is safe because an Enter that wakes up later
		// sees a request that is newer than itself and undoes its own work, so this one stays.
		e.request().announce()
		_, rep, err := e.thawFile()
		rep.warn("thawed without the lock: %v", lockErr)
		return rep, err
	}
	defer release()
	defer e.request().clear(id)
	_, rep, err := e.thawFile()
	return rep, err
}

// Recover thaws a session whose host died or that is from before a reboot. A live one is left alone.
func (e *Engine) Recover() (healed bool, err error) {
	release, err := e.Lock(lockWait)
	if err != nil {
		return false, err
	}
	defer release()
	f, err := state.Read(e.Path)
	if errors.Is(err, fs.ErrNotExist) {
		plans, err := e.Power.List()
		if err != nil || !slices.ContainsFunc(plans, power.IsComa) {
			return false, err
		}
	} else if err == nil && e.isLive(f) {
		return false, nil
	}
	_, _, err = e.thawFile()
	return err == nil, err
}

// SetDeep switches between Coma and Deep Coma. Only the CPU cap and the mode change.
func (e *Engine) SetDeep(deep bool, cpuMax int) error {
	seen := e.request().current()
	release, err := e.Lock(lockWait)
	if err != nil {
		return err
	}
	defer release()
	f, active := e.Current()
	if !active {
		return ErrNotActive
	}
	f.Mode = ModeComa
	if deep {
		f.Mode = ModeDeep
	}
	if err = e.Power.SetCPUMax(f.ComaPlan, cpuMax); err == nil {
		err = e.save(f)
	}
	if e.request().newSince(seen) {
		// A thaw that ran without the lock may have been undone by the two calls above.
		_, _, undoErr := e.undo(f)
		return errors.Join(ErrAborted, undoErr)
	}
	return err
}

// Current reads the session without locking. active is false when there is none, or when its host
// is gone or from before a reboot; f is then what Recover would undo.
func (e *Engine) Current() (f state.File, active bool) {
	f, err := state.Read(e.Path)
	return f, err == nil && e.isLive(f)
}

func (e *Engine) isLive(f state.File) bool {
	// Without a creation time (old format) a reused PID would look like a host forever.
	if f.Host.PID == 0 || f.Host.Created == 0 {
		return false
	}
	boot := e.Boot()
	return (f.Boot == "" || boot == "" || f.Boot == boot) && e.Freezer.Alive(f.Host)
}

func (e *Engine) save(f state.File) error {
	write := e.write
	if write == nil {
		write = state.Write
	}
	if err := write(e.Path, f); err != nil {
		return fmt.Errorf("save state: %w", err)
	}
	return nil
}

// thawFile undoes whatever the state file says and returns what is left.
func (e *Engine) thawFile() (state.File, Report, error) {
	f, err := state.Read(e.Path)
	switch {
	case err == nil || errors.Is(err, fs.ErrNotExist):
		return e.undo(f)
	case errors.Is(err, state.ErrCorrupt):
		bad, moveErr := state.SetAside(e.Path)
		if moveErr != nil {
			return state.File{}, Report{}, errors.Join(err, moveErr, e.restorePower(state.File{}))
		}
		left, rep, undoErr := e.undo(state.File{})
		rep.warn("%v; kept as %s. Restart apps that do not respond", err, bad)
		return left, rep, undoErr
	default:
		return state.File{}, Report{}, errors.Join(ErrIncomplete, err, e.restorePower(state.File{}))
	}
}

// undo reverts a session, processes first because the user is waiting for them.
func (e *Engine) undo(f state.File) (left state.File, rep Report, err error) {
	e.modernize(&f)
	frozen, frozenErrs := undoAll(e, f.Frozen, e.Freezer.Resume)
	throttled, throttledErrs := undoAll(e, f.Throttled, e.Freezer.Unthrottle)
	rep.Frozen, rep.Throttled = len(f.Frozen)-len(frozen), len(f.Throttled)-len(throttled)
	errs := append(frozenErrs, throttledErrs...)
	powerErr := e.restorePower(f)

	if stuck := len(frozen) + len(throttled); stuck > 0 && f.Attempts+1 >= maxAttempts {
		rep.warn("gave up on %d processes after %d tries: %v", stuck, maxAttempts, errors.Join(errs...))
		frozen, throttled, errs = nil, nil, nil
	}
	if powerErr != nil {
		errs = append(errs, powerErr)
	}
	var removeErr error
	if len(errs) == 0 {
		if removeErr = state.Remove(e.Path); removeErr == nil {
			return state.File{}, rep, nil
		}
	}
	// No host, so that what is left never counts as a live session and never blocks Enter.
	left = state.File{
		OriginalPlan: f.OriginalPlan,
		ComaPlan:     f.ComaPlan,
		Frozen:       frozen,
		Throttled:    throttled,
		Boot:         f.Boot,
		Mode:         ModeThawing,
		At:           f.At,
		Trigger:      f.Trigger,
		Attempts:     f.Attempts + 1,
	}
	errs = append(errs, removeErr, guard(func() error { return e.save(left) }))
	return left, rep, errors.Join(append([]error{ErrIncomplete}, errs...)...)
}

// modernize gives old PID-only records an identity, and drops those whose PID went to a process
// that started after the freeze.
func (e *Engine) modernize(f *state.File) {
	at, err := time.Parse(time.RFC3339, f.At)
	if err != nil || e.identify == nil {
		return
	}
	latest := at.Add(time.Minute) // At was taken shortly before the old version listed processes
	resolve := func(id *freeze.ProcID) (gone bool) {
		if id.Created != 0 {
			return false
		}
		now, err := e.identify(id.PID)
		if err != nil {
			return errors.Is(err, freeze.ErrGone)
		}
		if filetime(now.Created).After(latest) {
			return true
		}
		*id = now
		return false
	}
	var frozen []freeze.ProcID
	for _, id := range f.Frozen {
		if !resolve(&id) {
			frozen = append(frozen, id)
		}
	}
	var throttled []freeze.Throttled
	for _, t := range f.Throttled {
		if !resolve(&t.ProcID) {
			throttled = append(throttled, t)
		}
	}
	f.Frozen, f.Throttled = frozen, throttled
}

// undoAll goes through every item before it retries the ones that failed.
func undoAll[T any](e *Engine, items []T, undo func(T) error) (left []T, errs []error) {
	left = items
	for try := range undoTries {
		if len(left) == 0 {
			break
		}
		e.backoff(try)
		var failed []T
		errs = nil
		for _, it := range slices.Backward(left) {
			if err := guard(func() error { return undo(it) }); err != nil {
				failed = append(failed, it)
				errs = append(errs, err)
			}
		}
		slices.Reverse(failed)
		left = failed
	}
	return left, errs
}

func (e *Engine) backoff(try int) {
	if try == 0 {
		return
	}
	sleep := e.sleep
	if sleep == nil {
		sleep = time.Sleep
	}
	sleep(time.Duration(try*try) * 50 * time.Millisecond)
}

// guard keeps one panic from stopping the rest of an undo.
func guard(do func() error) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("panic: %v", r)
		}
	}()
	return do()
}

func filetime(t uint64) time.Time {
	ft := windows.Filetime{HighDateTime: uint32(t >> 32), LowDateTime: uint32(t)}
	return time.Unix(0, ft.Nanoseconds())
}
