package main

import (
	"errors"
	"reflect"
	"strings"
	"testing"
)

// fakeMachine replaces everything that would act on the real one.
func fakeMachine(t *testing.T, canHibernate, canSleep bool) *[]string {
	t.Helper()
	a, h, s, o := powerAllowed, hibernateNow, sleepNow, turnScreenOff
	t.Cleanup(func() { powerAllowed, hibernateNow, sleepNow, turnScreenOff = a, h, s, o })
	did := &[]string{}
	act := func(name string) func() error {
		return func() error { *did = append(*did, name); return nil }
	}
	powerAllowed = func(name string) bool {
		return name == "IsPwrHibernateAllowed" && canHibernate || name == "IsPwrSuspendAllowed" && canSleep
	}
	hibernateNow, sleepNow, turnScreenOff = act("hibernate"), act("sleep"), act("screen off")
	return did
}

func TestCriticalStepsSkipTheImpossible(t *testing.T) {
	for _, c := range []struct {
		hibernate, sleep bool
		did              string
		reports          int
	}{
		{true, true, "hibernate", 0},
		{true, false, "hibernate", 0},
		{false, true, "sleep", 1},
		{false, false, "screen off", 3},
	} {
		did := fakeMachine(t, c.hibernate, c.sleep)
		var reports []string
		if err := powerDown(criticalSteps(), func(msg string) { reports = append(reports, msg) }); err != nil {
			t.Errorf("%+v: %v", c, err)
		}
		if !reflect.DeepEqual(*did, []string{c.did}) || len(reports) != c.reports {
			t.Errorf("%+v: did %v, reported %q", c, *did, reports)
		}
		if c.did == "screen off" && !strings.Contains(reports[2], "screen was turned off, Windows sleeps on its own timer") {
			t.Errorf("the outcome is not honest: %q", reports[2])
		}
	}
}

func TestDisplayOffFailureIsAnError(t *testing.T) {
	fakeMachine(t, false, false)
	turnScreenOff = func() error { return errors.New("no window station") }
	err := powerDown(criticalSteps(), func(string) {})
	if err == nil || !strings.Contains(err.Error(), "no window station") {
		t.Fatalf("err = %v", err)
	}
}

func TestPowerAllowedLive(t *testing.T) {
	for _, name := range []string{"IsPwrHibernateAllowed", "IsPwrSuspendAllowed"} {
		t.Logf("live: %s = %v", name, askPowrprof(name))
	}
}

func TestPowerDown(t *testing.T) {
	var ran, reports []string
	step := func(name string, err error) powerStep {
		return powerStep{name, func() error { ran = append(ran, name); return err }}
	}
	report := func(msg string) {
		ran = append(ran, "report")
		reports = append(reports, msg)
	}
	reset := func() { ran, reports = nil, nil }

	// First step working: nothing else runs, nothing reported.
	if err := powerDown([]powerStep{step("hibernate", nil), step("sleep", nil)}, report); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(ran, []string{"hibernate"}) {
		t.Fatalf("ran = %v", ran)
	}

	// Failure is reported before the fallback runs (network is gone once asleep).
	reset()
	if err := powerDown([]powerStep{step("hibernate", errors.New("not enabled")), step("sleep", nil)}, report); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(ran, []string{"hibernate", "report", "sleep"}) {
		t.Fatalf("ran = %v", ran)
	}
	if !strings.Contains(reports[0], "hibernate") || !strings.Contains(reports[0], "not enabled") {
		t.Fatalf("report = %q", reports[0])
	}

	// Every step failing returns an error naming all of them.
	reset()
	err := powerDown([]powerStep{step("hibernate", errors.New("a")), step("sleep", errors.New("b"))}, report)
	if err == nil || !strings.Contains(err.Error(), "hibernate: a") || !strings.Contains(err.Error(), "sleep: b") {
		t.Fatalf("err = %v", err)
	}
	if len(reports) != 2 {
		t.Fatalf("reports = %v", reports)
	}
}
