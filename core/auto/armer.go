package auto

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/windows"
)

// Values of the Windows lid close action.
const (
	LidNothing   uint32 = 0
	LidSleep     uint32 = 1
	LidHibernate uint32 = 2
	LidShutdown  uint32 = 3
)

// LidPower is the part of core/power the Armer needs.
type LidPower interface {
	ActiveGUID() (string, error)
	// Lookup reports whether the plan still exists and whether it is a Coma clone.
	Lookup(guid string) (exists, coma bool, err error)
	LidAction(guid string) (ac, dc uint32, err error)
	SetLidAction(guid string, ac, dc uint32) error
}

// Armed is a plan whose battery lid action is held, with the user's own values.
type Armed struct {
	Plan string `json:"plan"`
	AC   uint32 `json:"ac"` // informational: the plugged-in action is never changed
	DC   uint32 `json:"dc"`
}

type armedFile struct {
	Version int     `json:"version"`
	Armed   []Armed `json:"armed"`
}

// Armer holds the battery lid action of the user's active plan at "do nothing".
//
// Every record is on disk before its plan is touched. A recorded plan that still
// reads "do nothing" is ours to restore; one that reads anything else was never
// changed, was already restored, or was changed by the user since. That makes
// every step safe to interrupt and repeat.
type Armer struct {
	Path  string
	Power LidPower
	// Lock is optional and keeps other processes that use the same Path out. Without it one could
	// restore a plan while another arms it, which loses the user's setting.
	Lock func(timeout time.Duration) (release func(), err error)

	mu     sync.Mutex
	write  func(path string, b []byte) error // tests inject faults here
	remove func(path string) error
}

var errCorrupt = errors.New("armed file is unreadable")

// Sync arms the active plan, or disarms everything when want is false. It is
// cheap when nothing changed.
func (a *Armer) Sync(want bool) error {
	if !want {
		return a.Disarm()
	}
	release, err := a.lock()
	if err != nil {
		return err
	}
	defer release()

	active, err := a.Power.ActiveGUID()
	if err != nil {
		return fmt.Errorf("active plan: %w", err)
	}
	exists, coma, err := a.Power.Lookup(active)
	if err != nil {
		return fmt.Errorf("look up active plan: %w", err)
	}
	// While Coma is active the user's plan stays armed for the thaw.
	if coma || !exists {
		return nil
	}

	recs, err := a.load()
	if errors.Is(err, errCorrupt) {
		if err := a.disarmCorrupt(); err != nil {
			return err
		}
		recs = nil
	} else if err != nil {
		return err
	}

	// Arm the new plan before letting go of the old one, so no gap is left.
	recs, holdErr := a.hold(recs, active)
	return errors.Join(holdErr, a.restore(recs, active))
}

// Disarm gives every held plan its own lid action back. It works from a fresh
// process and keeps the record of anything it could not restore.
func (a *Armer) Disarm() error {
	release, err := a.lock()
	if err != nil {
		return err
	}
	defer release()
	recs, err := a.load()
	if errors.Is(err, errCorrupt) {
		return a.disarmCorrupt()
	}
	if err != nil {
		return err
	}
	return a.restore(recs, "")
}

func (a *Armer) lock() (release func(), err error) {
	a.mu.Lock()
	if a.Lock == nil {
		return a.mu.Unlock, nil
	}
	other, err := a.Lock(3 * time.Second)
	if err != nil {
		a.mu.Unlock()
		return nil, fmt.Errorf("lid action: %w", err)
	}
	return func() { other(); a.mu.Unlock() }, nil
}

// Held returns the user's own settings for the active plan while its lid action
// is being held off. Read it before Sync, and use Armed.DC to choose between
// sleep, hibernate and shutdown when Decision.Sleep is set.
func (a *Armer) Held() (Armed, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	recs, err := a.load()
	if err != nil || len(recs) == 0 {
		return Armed{}, false
	}
	active, err := a.Power.ActiveGUID()
	if err != nil {
		return Armed{}, false
	}
	i := find(recs, active)
	if i < 0 {
		return Armed{}, false
	}
	_, dc, err := a.Power.LidAction(active)
	if err != nil || dc != LidNothing {
		return Armed{}, false
	}
	return recs[i], true
}

func (a *Armer) hold(recs []Armed, plan string) ([]Armed, error) {
	ac, dc, err := a.Power.LidAction(plan)
	if err != nil {
		return recs, fmt.Errorf("read lid action: %w", err)
	}
	// Either already held, or the user's own choice, which needs no holding.
	if dc == LidNothing {
		return recs, nil
	}
	want := Armed{Plan: plan, AC: ac, DC: dc}
	next := append([]Armed(nil), recs...)
	if i := find(next, plan); i < 0 {
		next = append(next, want)
	} else {
		next[i] = want
	}
	if err := a.save(recs, next); err != nil {
		return recs, fmt.Errorf("record lid action: %w", err)
	}
	return next, a.set(plan, ac, LidNothing)
}

// restore undoes every record except the one for keep, and forgets the ones
// that are done.
func (a *Armer) restore(recs []Armed, keep string) error {
	var left []Armed
	var errs []error
	for _, r := range recs {
		if keep != "" && samePlan(r.Plan, keep) {
			left = append(left, r)
			continue
		}
		if err := a.restoreOne(r); err != nil {
			errs = append(errs, fmt.Errorf("restore lid action of %s: %w", r.Plan, err))
			left = append(left, r)
		}
	}
	return errors.Join(append(errs, a.save(recs, left))...)
}

func (a *Armer) restoreOne(r Armed) error {
	exists, coma, err := a.Power.Lookup(r.Plan)
	if err != nil {
		return err
	}
	if !exists || coma {
		return nil
	}
	ac, dc, err := a.Power.LidAction(r.Plan)
	if err != nil {
		return err
	}
	if dc != LidNothing {
		return nil
	}
	return a.set(r.Plan, ac, r.DC)
}

// disarmCorrupt handles a file that proves something was armed but not what.
// Sleep is the Windows default, and a laptop left awake in a bag is worse than
// a lid setting the user has to pick again.
func (a *Armer) disarmCorrupt() error {
	active, err := a.Power.ActiveGUID()
	if err != nil {
		return err
	}
	exists, coma, err := a.Power.Lookup(active)
	if err != nil {
		return err
	}
	if coma || !exists {
		return fmt.Errorf("%w; waiting for the user's own plan to be active", errCorrupt)
	}
	if err := a.restoreOne(Armed{Plan: active, DC: LidSleep}); err != nil {
		return err
	}
	return a.removeFile()
}

func (a *Armer) set(plan string, ac, dc uint32) error {
	if err := a.Power.SetLidAction(plan, ac, dc); err != nil {
		return fmt.Errorf("set lid action: %w", err)
	}
	_, got, err := a.Power.LidAction(plan)
	if err != nil {
		return fmt.Errorf("verify lid action: %w", err)
	}
	if got != dc {
		return fmt.Errorf("lid action did not stick: want %d, got %d", dc, got)
	}
	return nil
}

func (a *Armer) load() ([]Armed, error) {
	b, err := os.ReadFile(a.Path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var f armedFile
	if err := json.Unmarshal(b, &f); err != nil {
		return nil, fmt.Errorf("%w: %v", errCorrupt, err)
	}
	for _, r := range f.Armed {
		if r.Plan == "" || r.DC == LidNothing || r.DC > LidShutdown {
			return nil, fmt.Errorf("%w: bad record %+v", errCorrupt, r)
		}
	}
	// "null" and "{}" parse, but we never write a file without records.
	if len(f.Armed) == 0 {
		return nil, fmt.Errorf("%w: no records", errCorrupt)
	}
	return f.Armed, nil
}

func (a *Armer) save(old, next []Armed) error {
	if len(next) == 0 {
		if len(old) == 0 {
			return nil
		}
		return a.removeFile()
	}
	if len(old) == len(next) {
		same := true
		for i := range old {
			same = same && old[i] == next[i]
		}
		if same {
			return nil
		}
	}
	b, err := json.MarshalIndent(armedFile{Version: 1, Armed: next}, "", "  ")
	if err != nil {
		return err
	}
	if a.write != nil {
		return a.write(a.Path, b)
	}
	return writeDurable(a.Path, b)
}

func (a *Armer) removeFile() error {
	remove := os.Remove
	if a.remove != nil {
		remove = a.remove
	}
	_ = os.Remove(a.Path + ".tmp") // left behind if we died mid-write
	err := retry(func() error { return remove(a.Path) })
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

// writeDurable returns only once the new content is on disk, because the power
// setting is changed right after.
func writeDurable(path string, b []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	f, err := os.Create(tmp)
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = replace(tmp, path)
	}
	if err != nil {
		_ = os.Remove(tmp)
	}
	return err
}

func replace(from, to string) error {
	f, err := windows.UTF16PtrFromString(from)
	if err != nil {
		return err
	}
	t, err := windows.UTF16PtrFromString(to)
	if err != nil {
		return err
	}
	return retry(func() error {
		return windows.MoveFileEx(f, t, windows.MOVEFILE_REPLACE_EXISTING|windows.MOVEFILE_WRITE_THROUGH)
	})
}

// retry rides out antivirus and indexers that briefly hold a fresh file open.
func retry(op func() error) error {
	var err error
	for i := 0; i < 10; i++ {
		err = op()
		if !errors.Is(err, windows.ERROR_SHARING_VIOLATION) && !errors.Is(err, windows.ERROR_ACCESS_DENIED) {
			return err
		}
		time.Sleep(20 * time.Millisecond)
	}
	return err
}

func find(recs []Armed, plan string) int {
	for i, r := range recs {
		if samePlan(r.Plan, plan) {
			return i
		}
	}
	return -1
}

func samePlan(a, b string) bool {
	return strings.EqualFold(strings.Trim(a, "{} "), strings.Trim(b, "{} "))
}
