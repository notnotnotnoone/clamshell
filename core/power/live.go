package power

import (
	"fmt"
	"os/exec"
	"strings"
)

const (
	subProcessorGUID    = "54533251-82be-4824-96c1-47b60b740d00"
	procThrottleMaxGUID = "bc5038f7-23e0-4960-96da-33abaf5935ec" // PROCTHROTTLEMAX
	perfBoostModeGUID   = "be337238-0d82-4146-a960-4f3749d470c7" // PERFBOOSTMODE
	subButtonsGUID      = "4f971e89-eebd-4455-a8de-9e59040e7347" // SUB_BUTTONS
	lidActionGUID       = "5ca83367-6e45-459f-a27b-476b1d01c936" // LIDACTION
)

func run(args ...string) (string, error) {
	out, err := exec.Command("powercfg", args...).CombinedOutput()
	return string(out), err
}

// List calls powercfg /list and parses. Live read-only.
func List() ([]Plan, error) {
	out, err := run("/list")
	if err != nil && strings.TrimSpace(out) == "" {
		return nil, fmt.Errorf("powercfg /list: %w", err)
	}
	return ParseList(out), nil
}

// Clone duplicates guid into name, renames the new scheme, and returns its GUID.
func Clone(guid, name string) (string, error) {
	out, err := run("-duplicatescheme", guid)
	if err != nil {
		return "", fmt.Errorf("duplicate: %v: %s", err, out)
	}
	if pl := ParseList(out); len(pl) > 0 {
		newGUID := pl[0].GUID
		if out2, err := run("/changename", newGUID, name); err != nil {
			return "", fmt.Errorf("changename: %v: %s", err, out2)
		}
		return newGUID, nil
	}
	// Fallback: inspect scheme list if -duplicatescheme output lacked a GUID.
	plans, err := List()
	if err != nil {
		return "", err
	}
	for _, p := range plans {
		if strings.EqualFold(p.Name, name) {
			return p.GUID, nil
		}
	}
	return "", fmt.Errorf("clone created but GUID not found: %s", out)
}

// Activate sets active scheme.
func Activate(guid string) error {
	out, err := run("/setactive", guid)
	if err != nil {
		return fmt.Errorf("setactive: %v: %s", err, out)
	}
	return nil
}

// SetCPUMax updates PROCTHROTTLEMAX on DC for scheme_current and re-activates
// scheme_current so Windows applies the change immediately.
func SetCPUMax(cpuMax int) error {
	if out, err := run("/setdcvalueindex", "scheme_current", subProcessorGUID, procThrottleMaxGUID, fmt.Sprint(cpuMax)); err != nil {
		return fmt.Errorf("setdcvalueindex PROCTHROTTLEMAX: %v: %s", err, out)
	}
	if out, err := run("/setactive", "scheme_current"); err != nil {
		return fmt.Errorf("setactive scheme_current: %v: %s", err, out)
	}
	return nil
}

// Tune applies coma DC values: standby Never(0), monitor 1, lid 0, cpuMax, boost off (best-effort),
// then re-activates scheme_current so Windows applies the changes.
func Tune(cpuMax int) error {
	sets := [][]string{
		{"/change", "standby-timeout-dc", "0"},
		{"/change", "monitor-timeout-dc", "1"},
		{"/setdcvalueindex", "scheme_current", subButtonsGUID, lidActionGUID, "0"},
	}
	for _, s := range sets {
		if out, err := run(s...); err != nil {
			return fmt.Errorf("%v: %v: %s", s, err, out)
		}
	}
	// PERFBOOSTMODE may be hidden or unsupported on some CPUs/firmware; keep best-effort.
	_, _ = run("/setdcvalueindex", "scheme_current", subProcessorGUID, perfBoostModeGUID, "0")

	return SetCPUMax(cpuMax)
}

// Delete removes a scheme.
func Delete(guid string) error {
	out, err := run("/delete", guid)
	if err != nil {
		return fmt.Errorf("delete: %v: %s", err, out)
	}
	return nil
}
