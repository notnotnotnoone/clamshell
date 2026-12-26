package batt

import "testing"

func TestFormatRemaining(t *testing.T) {
	if got := FormatRemaining(3*3600+42*60, false, false); got != "3h 42m" {
		t.Fatalf("got %q want 3h 42m", got)
	}
	if got := FormatRemaining(48*60, false, false); got != "48m" {
		t.Fatalf("got %q want 48m", got)
	}
	if got := FormatRemaining(100, true, false); got != "charging" {
		t.Fatalf("got %q want charging", got)
	}
	if got := FormatRemaining(100, false, true); got != "AC" {
		t.Fatalf("got %q want AC", got)
	}
	if got := FormatRemaining(-1, false, false); got != "—" {
		t.Fatalf("got %q want —", got)
	}
}

func TestReadLiveSmoke(t *testing.T) {
	st, err := Read()
	if err != nil {
		t.Fatalf("Read() failed: %v", err)
	}
	t.Logf("live battery: %+v", st)
	if st.Percent < 0 || st.Percent > 100 {
		t.Fatalf("unexpected percent %d", st.Percent)
	}
}

func TestQuickAndBaseStatusEdgeCases(t *testing.T) {
	driver := systemBatteryState{BatteryPresent: 1, AcOnLine: 1, MaxCapacity: 50000, RemainingCapacity: 20000}
	cases := []struct {
		name      string
		s         sysPowerStatus
		sbsOK     bool
		pct       int
		onAC, ok  bool
		readPct   int
		noBattery bool
		acOnline  bool
	}{
		{"on battery", sysPowerStatus{ACLineStatus: 0, BatteryLifePct: 57}, true, 57, false, true, 57, false, false},
		{"charging", sysPowerStatus{ACLineStatus: 1, BatteryFlag: 8, BatteryLifePct: 57}, true, 57, true, true, 57, false, true},
		{"desktop", sysPowerStatus{ACLineStatus: 1, BatteryFlag: 128, BatteryLifePct: 255}, false, 100, true, false, 100, true, true},
		{"unknown percent", sysPowerStatus{ACLineStatus: 0, BatteryLifePct: 255}, true, 100, false, false, 40, false, false},
		{"unknown source", sysPowerStatus{ACLineStatus: 255, BatteryLifePct: 57}, true, 57, true, false, 57, false, true},
		{"all unknown, battery found", sysPowerStatus{ACLineStatus: 255, BatteryFlag: 255, BatteryLifePct: 255}, true, 100, true, false, 40, false, true},
		{"all unknown, no battery", sysPowerStatus{ACLineStatus: 255, BatteryFlag: 255, BatteryLifePct: 255}, false, 100, true, false, 100, true, true},
	}
	for _, c := range cases {
		if pct, onAC, ok := c.s.quick(); pct != c.pct || onAC != c.onAC || ok != c.ok {
			t.Errorf("%s: quick = %d %v %v", c.name, pct, onAC, ok)
		}
		if st := baseStatus(c.s, driver, c.sbsOK); st.Percent != c.readPct || st.NoBattery != c.noBattery || st.ACOnline != c.acOnline {
			t.Errorf("%s: base = %+v", c.name, st)
		}
	}
}

func TestQuickLive(t *testing.T) {
	pct, onAC, ok := Quick()
	t.Logf("live: percent=%d onAC=%v ok=%v", pct, onAC, ok)
	if pct < 0 || pct > 100 {
		t.Fatalf("unexpected percent %d", pct)
	}
}
