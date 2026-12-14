package main

import (
	"errors"
	"reflect"
	"strings"
	"testing"
)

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
