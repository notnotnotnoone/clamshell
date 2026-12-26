package session

import (
	"errors"
	"fmt"
	"strings"

	"clamshell/core/power"
	"clamshell/core/state"
)

// Power is the part of core/power the engine needs.
type Power interface {
	List() ([]power.Plan, error)
	ActiveGUID() (string, error)
	Clone(srcGUID, name string) (string, error)
	Activate(guid string) error
	Delete(guid string) error
	TuneComa(guid string, cpuMax int) error
	SetCPUMax(guid string, cpuMax int) error
	Heal(preferred string) (changed bool, err error)
}

type realPower struct{}

func (realPower) List() ([]power.Plan, error)             { return power.List() }
func (realPower) ActiveGUID() (string, error)             { return power.ActiveGUID() }
func (realPower) Clone(src, name string) (string, error)  { return power.Clone(src, name) }
func (realPower) Activate(guid string) error              { return power.Activate(guid) }
func (realPower) Delete(guid string) error                { return power.Delete(guid) }
func (realPower) TuneComa(guid string, cpuMax int) error  { return power.TuneComa(guid, cpuMax) }
func (realPower) SetCPUMax(guid string, cpuMax int) error { return power.SetCPUMax(guid, cpuMax) }
func (realPower) Heal(preferred string) (bool, error)     { return power.Heal(preferred) }

// originalPlan returns the plan to come back to. It is never a Coma plan: if one is active,
// it is left behind first.
func (e *Engine) originalPlan(preferred string) (string, error) {
	for range 2 {
		plans, err := e.Power.List()
		if err != nil {
			return "", fmt.Errorf("list power plans: %w", err)
		}
		for _, p := range plans {
			if p.Active && !power.IsComa(p) {
				return p.GUID, nil
			}
		}
		if _, err := e.Power.Heal(preferred); err != nil {
			return "", fmt.Errorf("leave old Coma plan: %w", err)
		}
	}
	return "", errors.New("no power plan to return to")
}

// restorePower leaves Coma, deletes its plans and checks the result.
func (e *Engine) restorePower(f state.File) (err error) {
	for try := range undoTries {
		e.backoff(try)
		if err = guard(func() error { return e.restorePowerOnce(f) }); err == nil {
			return nil
		}
	}
	return fmt.Errorf("restore power plan: %w", err)
}

func (e *Engine) restorePowerOnce(f state.File) error {
	plans, err := e.Power.List()
	if err != nil {
		return err
	}
	target := power.PickOriginal(plans, f.OriginalPlan)
	active, err := e.Power.ActiveGUID()
	if err != nil {
		return err
	}
	// If the user picked another plan during Coma, that choice stays.
	if target != "" && inComa(plans, active, f.ComaPlan) {
		if err := e.Power.Activate(target); err != nil {
			return err
		}
	}
	if _, err := e.Power.Heal(target); err != nil {
		return err
	}
	if plans, err = e.Power.List(); err != nil {
		return err
	}
	for _, p := range plans {
		if power.IsComa(p) {
			return fmt.Errorf("Coma plan %s is still there", p.GUID)
		}
	}
	if active, err = e.Power.ActiveGUID(); err != nil {
		return err
	}
	if inComa(plans, active, f.ComaPlan) {
		return fmt.Errorf("Coma plan %s is still active", active)
	}
	return nil
}

func inComa(plans []power.Plan, active, comaPlan string) bool {
	if comaPlan != "" && strings.EqualFold(active, comaPlan) {
		return true
	}
	for _, p := range plans {
		if strings.EqualFold(p.GUID, active) {
			return power.IsComa(p)
		}
	}
	return false
}
