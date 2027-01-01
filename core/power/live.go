// Package power manages Windows power plans through powrprof.dll.
//
// Activate, SetCPUMax and SetLidAction read the active plan and then set it, which Windows cannot do
// atomically. Callers in different processes must serialize them (the Local\Clamshell.State mutex).
package power

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"golang.org/x/sys/windows"
)

// ComaName is the exact name of every plan Clamshell creates.
const ComaName = "Coma"

// comaPrefix starts the GUID of every plan Clamshell creates, so that a copy is recognized even when
// it never got its name.
const comaPrefix = "c0ac0ac0-c1a5-4e11-"

// ErrCannotStayAwake means that under this plan the laptop would sleep with the lid closed.
var ErrCannotStayAwake = errors.New("Windows did not accept the settings that keep the laptop awake with the lid closed")

const balancedGUID = "381b4222-f694-41f0-9685-ff5bb260df2e"

// Plans that ship with Windows are never ours, whatever they were renamed to.
var builtin = map[string]bool{
	balancedGUID:                           true,
	"8c5e7fda-e8bf-4a96-9a85-a6e23a8c635c": true, // High performance
	"a1841308-3541-4fab-bc81-f71556f20b4a": true, // Power saver
	"e9a42b02-d5df-448d-aa00-03f14749eb61": true, // Ultimate Performance
}

const (
	subProcessor = "54533251-82be-4824-96c1-47b60b740d00"
	subButtons   = "4f971e89-eebd-4455-a8de-9e59040e7347"
	subSleep     = "238c9fa8-0aad-41ed-83f4-97be242c8f20"
	subVideo     = "7516b95f-f776-4464-8c53-06167f40cc99"
)

var (
	lidAction   = setting{subButtons, "5ca83367-6e45-459f-a27b-476b1d01c936"}
	standbyIdle = setting{subSleep, "29f6c1db-86da-48c5-9fdb-f2b67b1f44da"}
	// Hidden: how soon Windows sleeps again after waking with nobody there.
	unattendedIdle = setting{subSleep, "7bc4a2f9-d8fc-4469-b07b-33eb785aaca0"}
	videoIdle      = setting{subVideo, "3c0bc021-c8a8-4e07-a973-6b14cbcb2b7e"}
	boostMode      = setting{subProcessor, "be337238-0d82-4146-a960-4f3749d470c7"}

	// One entry per processor efficiency class. Hybrid CPUs use the later ones.
	cpuClasses = []struct{ min, max setting }{
		{setting{subProcessor, "893dee8e-2bef-41e0-89c6-b55d0929964c"}, setting{subProcessor, "bc5038f7-23e0-4960-96da-33abaf5935ec"}},
		{setting{subProcessor, "893dee8e-2bef-41e0-89c6-b55d0929964d"}, setting{subProcessor, "bc5038f7-23e0-4960-96da-33abaf5935ed"}},
		{setting{subProcessor, "893dee8e-2bef-41e0-89c6-b55d0929964e"}, setting{subProcessor, "bc5038f7-23e0-4960-96da-33abaf5935ee"}},
	}
)

const (
	activateTries = 5
	deleteTries   = 3
	healRounds    = 3
	settle        = 50 * time.Millisecond
)

// Plan is one Windows power plan.
type Plan struct {
	GUID   string
	Name   string
	Active bool
}

// List returns every power plan.
func List() ([]Plan, error) { return live.list() }

// ActiveGUID returns the active plan.
func ActiveGUID() (string, error) { return live.sys.active() }

// Clone duplicates a plan under a new name and returns the new GUID.
func Clone(srcGUID, name string) (string, error) { return live.clone(srcGUID, name) }

// Activate switches plans, retrying until the switch survives a short settle time.
func Activate(guid string) error { return live.activate(guid) }

// Delete removes a Coma plan. It refuses the active plan and any plan Clamshell did not create.
// A plan that is already gone is not an error.
func Delete(guid string) error { return live.delete(guid) }

// TuneComa writes the Coma settings to a Coma plan without activating it. It refuses any other plan.
// The error is ErrCannotStayAwake when the plan must not be used for Coma.
func TuneComa(guid string, cpuMax int) error { return live.tuneComa(guid, cpuMax) }

// SetCPUMax caps the CPU of a Coma plan, plugged in and on battery, clamped to 5..100. It refuses any other plan.
func SetCPUMax(guid string, cpuMax int) error { return live.setCPUMax(guid, cpuMax) }

// LidAction returns what closing the lid does under a plan, plugged in and on battery.
func LidAction(guid string) (ac, dc uint32, err error) { return live.lidAction(guid) }

// SetLidAction changes what closing the lid does under a plan.
func SetLidAction(guid string, ac, dc uint32) error { return live.setLidAction(guid, ac, dc) }

// Heal leaves the Coma plan if it is active and deletes every leftover Coma plan. On a healthy machine
// it only reads. It ends a running Coma session's power plan, so check for one first.
//
// With only Coma plans left it activates the well-known Balanced plan. If Windows no longer has that
// either, it returns an error and the active Coma plan stays, since Windows needs one active plan;
// `powercfg /restoredefaultschemes` is the manual way out, as it also wipes custom plans.
func Heal(preferred string) (changed bool, err error) { return live.heal(preferred) }

// IsComa reports whether Clamshell created the plan.
func IsComa(p Plan) bool {
	guid := strings.ToLower(p.GUID)
	return (p.Name == ComaName || strings.HasPrefix(guid, comaPrefix)) && !builtin[guid]
}

// PickOriginal chooses the plan to return to: preferred, else Balanced, else the first plan that is
// not a Coma plan. It returns "" when only Coma plans exist.
func PickOriginal(plans []Plan, preferred string) string {
	preferred, _ = normalize(preferred)
	first, balanced := "", ""
	for _, p := range plans {
		switch {
		case IsComa(p):
			continue
		case preferred != "" && strings.EqualFold(p.GUID, preferred):
			return p.GUID
		case strings.EqualFold(p.GUID, balancedGUID):
			balanced = p.GUID
		}
		if first == "" {
			first = p.GUID
		}
	}
	if balanced != "" {
		return balanced
	}
	return first
}

type manager struct {
	sys   system
	sleep func(time.Duration)
}

var live = manager{sys: winPower{}, sleep: time.Sleep}

func (m manager) list() ([]Plan, error) {
	active, err := m.sys.active()
	if err != nil {
		return nil, err
	}
	guids, err := m.sys.schemes()
	if err != nil {
		return nil, err
	}
	plans := make([]Plan, 0, len(guids))
	for _, g := range guids {
		name, _ := m.sys.name(g) // unnamed plans still count, and are never treated as Coma
		plans = append(plans, Plan{GUID: g, Name: name, Active: g == active})
	}
	return plans, nil
}

func (m manager) clone(src, name string) (string, error) {
	src, err := normalize(src)
	if err != nil {
		return "", err
	}
	random, err := windows.GenerateGUID()
	if err != nil {
		return "", err
	}
	want := comaPrefix + fromGUID(random)[len(comaPrefix):]
	guid, err := m.sys.duplicate(src, want)
	if err != nil {
		_ = m.sys.remove(want) // a failed copy may still exist
		return "", err
	}
	if err := m.sys.setName(guid, name); err != nil {
		return "", errors.Join(err, m.sys.remove(guid))
	}
	return guid, nil
}

func (m manager) activate(guid string) error {
	want, err := normalize(guid)
	if err != nil {
		return err
	}
	var last error
	for range activateTries {
		setErr := m.sys.setActive(want)
		m.sleep(settle)
		got, err := m.sys.active()
		switch {
		case err == nil && got == want:
			return nil
		case setErr != nil:
			last = setErr
		case err != nil:
			last = err
		default:
			last = fmt.Errorf("%s is active instead", got)
		}
	}
	return fmt.Errorf("activate plan %s: %w", want, last)
}

func (m manager) delete(guid string) error {
	guid, err := normalize(guid)
	if err != nil {
		return err
	}
	var last error
	for try := range deleteTries {
		if try > 0 {
			m.sleep(settle)
		}
		plans, err := m.list()
		if err != nil {
			return err
		}
		plan, found := Plan{}, false
		for _, p := range plans {
			if p.GUID == guid {
				plan, found = p, true
			}
		}
		switch {
		case !found:
			return nil
		case plan.Active:
			return fmt.Errorf("refusing to delete the active plan %s", guid)
		case !IsComa(plan):
			return fmt.Errorf("refusing to delete %q (%s): not a Coma plan", plan.Name, guid)
		}
		if last = m.sys.remove(guid); last == nil {
			return nil
		}
	}
	return fmt.Errorf("delete plan %s: %w", guid, last)
}

// comaGUID keeps the Coma caps from ever being written to one of the user's own plans.
func (m manager) comaGUID(guid string) (string, error) {
	guid, err := normalize(guid)
	if err != nil {
		return "", err
	}
	name, err := m.sys.name(guid)
	if err != nil {
		return "", err
	}
	if !IsComa(Plan{GUID: guid, Name: name}) {
		return "", fmt.Errorf("refusing to tune %q (%s): not a Coma plan", name, guid)
	}
	return guid, nil
}

func (m manager) tuneComa(guid string, cpuMax int) error {
	guid, err := m.comaGUID(guid)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrCannotStayAwake, err)
	}
	_ = m.sys.write(guid, boostMode, onAC, 0)      // missing on some CPUs
	_ = m.sys.write(guid, boostMode, onDC, 0)
	_ = m.sys.write(guid, unattendedIdle, onDC, 0) // hidden, so not guaranteed to exist
	awake := errors.Join(
		m.sys.write(guid, standbyIdle, onDC, 0), // never
		m.sys.write(guid, lidAction, onDC, 0),   // do nothing
	)
	if awake != nil {
		awake = fmt.Errorf("%w: %w", ErrCannotStayAwake, awake)
	}
	return errors.Join(
		awake,
		m.sys.write(guid, videoIdle, onDC, 60),
		m.sys.write(guid, lidAction, onAC, 0),
		m.capCPU(guid, cpuMax),
	)
}

func (m manager) setCPUMax(guid string, cpuMax int) error {
	guid, err := m.comaGUID(guid)
	if err != nil {
		return err
	}
	return errors.Join(m.capCPU(guid, cpuMax), m.reapply(guid))
}

func (m manager) capCPU(guid string, cpuMax int) error {
	limit := uint32(min(max(cpuMax, 5), 100))
	var result error
	for class, c := range cpuClasses {
		var errs []error
		for _, src := range []source{onAC, onDC} {
			if low, err := m.sys.read(guid, c.min, src); err == nil && low > limit {
				errs = append(errs, m.sys.write(guid, c.min, src, limit))
			}
			errs = append(errs, m.sys.write(guid, c.max, src, limit))
		}
		if err := errors.Join(errs...); class == 0 { // the other classes do not exist on every Windows version
			result = err
		}
	}
	return result
}

func (m manager) lidAction(guid string) (ac, dc uint32, err error) {
	if guid, err = normalize(guid); err != nil {
		return 0, 0, err
	}
	if ac, err = m.sys.read(guid, lidAction, onAC); err != nil {
		return 0, 0, err
	}
	if dc, err = m.sys.read(guid, lidAction, onDC); err != nil {
		return 0, 0, err
	}
	return ac, dc, nil
}

func (m manager) setLidAction(guid string, ac, dc uint32) error {
	guid, err := normalize(guid)
	if err != nil {
		return err
	}
	return errors.Join(
		m.sys.write(guid, lidAction, onAC, ac),
		m.sys.write(guid, lidAction, onDC, dc),
		m.reapply(guid),
	)
}

// reapply makes Windows pick up new values. They only take effect when the plan is set active again.
func (m manager) reapply(guid string) error {
	active, err := m.sys.active()
	if err != nil || active != guid {
		return err
	}
	return m.sys.setActive(guid)
}

func (m manager) heal(preferred string) (changed bool, err error) {
	for range healRounds { // another process may re-activate Coma while we clean up
		plans, listErr := m.list()
		if listErr != nil {
			return changed, listErr
		}
		err = nil
		for _, p := range plans {
			if !IsComa(p) {
				continue
			}
			if p.Active {
				if e := m.leaveComa(plans, preferred); e != nil {
					err = errors.Join(err, e)
					continue
				}
				changed = true
			}
			if e := m.delete(p.GUID); e != nil {
				err = errors.Join(err, e)
				continue
			}
			changed = true
		}
		if err == nil {
			break
		}
	}
	return changed, err
}

func (m manager) leaveComa(plans []Plan, preferred string) error {
	target := PickOriginal(plans, preferred)
	if target == "" {
		target = balancedGUID
	}
	err := m.activate(target)
	if err != nil && target != balancedGUID && m.activate(balancedGUID) == nil {
		return nil
	}
	return err
}
