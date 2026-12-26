package freeze

import (
	"encoding/json"
	"errors"
	"fmt"
	"testing"

	"golang.org/x/sys/windows"
)

func TestPickEfficiencyCore(t *testing.T) {
	var hybrid, homo []cpuSetEntry
	for i := range 16 {
		eff := uint8(1) // P-cores 0..7, E-cores 8..15
		if i >= 8 {
			eff = 0
		}
		hybrid = append(hybrid, cpuSetEntry{LogicalIndex: uint8(i), EfficiencyClass: eff})
	}
	for i := range 8 {
		homo = append(homo, cpuSetEntry{LogicalIndex: uint8(i)})
	}
	cases := []struct {
		name    string
		entries []cpuSetEntry
		numCPU  int
		want    int
	}{
		{"hybrid", hybrid, 16, 15},
		{"homogeneous stays off core 0", homo, 8, 7},
		{"other group ignored", []cpuSetEntry{{Group: 1, LogicalIndex: 9}, {LogicalIndex: 3, EfficiencyClass: 1}}, 16, 3},
		{"no data", nil, 12, 11},
		{"no data, many cores", nil, 128, 63},
		{"no data, no count", nil, 0, 0},
	}
	for _, c := range cases {
		if got := pickEfficiencyCore(c.entries, c.numCPU); got != c.want {
			t.Errorf("%s: got %d want %d", c.name, got, c.want)
		}
	}
}

// needPin skips on machines where throttling deliberately does not pin.
func needPin(t *testing.T, id ProcID) (sys uint64) {
	t.Helper()
	h, err := open(id, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(h)
	_, sys, err = affinity(h)
	if err != nil {
		t.Fatal(err)
	}
	if corePin() == 0 || sys == corePin() || sys&3 != 3 {
		t.Skip("needs several cores in one processor group")
	}
	return sys
}

func capture(t *testing.T, id ProcID) Throttled {
	t.Helper()
	th, err := Capture(id)
	if err != nil {
		t.Fatal(err)
	}
	return th
}

func throttle(t *testing.T, id ProcID) Throttled {
	t.Helper()
	th := capture(t, id)
	if err := ApplyThrottle(th); err != nil {
		t.Fatal(err)
	}
	if got, want := read(t, id), (settings{windows.IDLE_PRIORITY_CLASS, corePin(), ecoOn}); got != want {
		t.Fatalf("throttled: got %+v want %+v", got, want)
	}
	return th
}

func unthrottle(t *testing.T, th Throttled) {
	t.Helper()
	if err := Unthrottle(th); err != nil {
		t.Fatal(err)
	}
}

func check(t *testing.T, what string, id ProcID, want settings) {
	t.Helper()
	if got := read(t, id); got != want {
		t.Fatalf("%s: got %+v want %+v", what, got, want)
	}
}

func TestThrottleRestoresExactOriginals(t *testing.T) {
	r := startRat(t)
	sys := needPin(t, r.id)
	for _, orig := range []settings{
		{windows.NORMAL_PRIORITY_CLASS, sys, ecoDefault},
		{windows.BELOW_NORMAL_PRIORITY_CLASS, 0b11, ecoOff},
		{windows.ABOVE_NORMAL_PRIORITY_CLASS, 0b10, ecoOn},
	} {
		write(t, r.id, orig)
		check(t, "setup", r.id, orig)
		capture(t, r.id)
		check(t, "capture is read only", r.id, orig)
		th := throttle(t, r.id)
		unthrottle(t, th)
		check(t, "restored", r.id, orig)
		unthrottle(t, th)
		check(t, "restored twice", r.id, orig)
	}
	r.mustRun("after throttling")
}

func TestThrottleByCrashedProcess(t *testing.T) {
	r, crasher := startRat(t), startRat(t)
	needPin(t, r.id)
	before := read(t, r.id)
	th := capture(t, r.id)
	crasher.askJSON("throttle", th)
	crasher.kill()
	if got := read(t, r.id); got.affinity != corePin() || got.eco != ecoOn {
		t.Fatalf("crasher did not throttle: %+v", got)
	}

	b, err := json.Marshal(th) // the record travels through the state file
	if err != nil {
		t.Fatal(err)
	}
	var loaded Throttled
	if err := json.Unmarshal(b, &loaded); err != nil || loaded != th {
		t.Fatalf("round trip: %+v %v", loaded, err)
	}
	unthrottle(t, loaded)
	check(t, "restored", r.id, before)
}

func TestUnthrottleFreesInheritingDescendants(t *testing.T) {
	r := startRat(t)
	sys := needPin(t, r.id)
	before := r.spawn("normal")
	own := settings{windows.IDLE_PRIORITY_CLASS, 0b10, ecoDefault}
	write(t, before, own)

	th := throttle(t, r.id)
	child := r.spawn("normal")
	if got := read(t, child); got.priority != windows.IDLE_PRIORITY_CLASS || got.affinity != corePin() || got.eco != ecoDefault {
		t.Fatalf("child inherited %+v", got)
	}
	unthrottle(t, th)
	check(t, "child", child, settings{windows.NORMAL_PRIORITY_CLASS, sys, ecoDefault})
	check(t, "child without our pin", before, own)
}

func TestUnthrottleFreesOrphans(t *testing.T) {
	r := startRat(t)
	sys := needPin(t, r.id)
	child := r.spawn("orphan")
	th := throttle(t, r.id)
	write(t, child, settings{windows.IDLE_PRIORITY_CLASS, corePin(), ecoDefault}) // as if inherited
	r.kill()
	unthrottle(t, th)
	check(t, "orphan", child, settings{windows.NORMAL_PRIORITY_CLASS, sys, ecoDefault})
}

func TestUnthrottleLegacyRecord(t *testing.T) {
	r := startRat(t)
	sys := needPin(t, r.id)
	throttle(t, r.id)
	unthrottle(t, Throttled{ProcID: ProcID{PID: r.id.PID}})
	want := settings{windows.NORMAL_PRIORITY_CLASS, sys, ecoDefault}
	check(t, "legacy", r.id, want)

	// No recorded mask and no pin of ours: the mask belongs to someone else.
	want.affinity = 0b10
	write(t, r.id, want)
	unthrottle(t, Throttled{ProcID: r.id})
	check(t, "foreign mask", r.id, want)
}

func TestCaptureNeverRecordsOurOwnThrottle(t *testing.T) {
	r := startRat(t)
	sys := needPin(t, r.id)
	throttle(t, r.id) // record lost
	unthrottle(t, capture(t, r.id))
	check(t, "healed", r.id, settings{windows.NORMAL_PRIORITY_CLASS, sys, ecoDefault})
}

func TestThrottleReusedOrDead(t *testing.T) {
	r := startRat(t)
	before := read(t, r.id)
	reused := capture(t, r.id)
	reused.Created++
	reused.Priority = windows.HIGH_PRIORITY_CLASS
	if err := ApplyThrottle(reused); !errors.Is(err, ErrGone) {
		t.Fatalf("ApplyThrottle on a reused PID: %v", err)
	}
	unthrottle(t, reused)
	check(t, "new owner of the PID", r.id, before)

	th := capture(t, r.id)
	r.kill()
	if _, err := Capture(r.id); !errors.Is(err, ErrGone) {
		t.Fatalf("Capture of a dead process: %v", err)
	}
	if err := ApplyThrottle(th); !errors.Is(err, ErrGone) {
		t.Fatalf("ApplyThrottle on a dead process: %v", err)
	}
	unthrottle(t, th)
}

func TestInheritedPriority(t *testing.T) {
	for parent, want := range map[uint32]uint32{
		windows.IDLE_PRIORITY_CLASS:         windows.IDLE_PRIORITY_CLASS,
		windows.BELOW_NORMAL_PRIORITY_CLASS: windows.BELOW_NORMAL_PRIORITY_CLASS,
		windows.HIGH_PRIORITY_CLASS:         windows.NORMAL_PRIORITY_CLASS,
		0:                                   windows.NORMAL_PRIORITY_CLASS,
	} {
		if got := inheritedPriority(parent); got != want {
			t.Errorf("parent %#x: got %#x want %#x", parent, got, want)
		}
	}
}

func TestBrowserGetsOnlyEcoQoS(t *testing.T) {
	r := startRat(t)
	needPin(t, r.id)
	browser := r.id
	browser.Name = "chrome.exe"
	for _, orig := range []settings{
		{windows.NORMAL_PRIORITY_CLASS, 0b11, ecoDefault},
		{windows.BELOW_NORMAL_PRIORITY_CLASS, 0b10, ecoOff},
		{windows.IDLE_PRIORITY_CLASS, 0b11, ecoOn}, // a background tab
	} {
		write(t, r.id, orig)
		th := capture(t, browser)
		if err := ApplyThrottle(th); err != nil {
			t.Fatal(err)
		}
		check(t, "slowed", r.id, settings{orig.priority, orig.affinity, ecoOn})

		// The record travels through the state file.
		b, err := json.Marshal(th)
		if err != nil {
			t.Fatal(err)
		}
		var loaded Throttled
		if err := json.Unmarshal(b, &loaded); err != nil || loaded != th {
			t.Fatalf("round trip: %+v %v", loaded, err)
		}
		unthrottle(t, loaded)
		check(t, "restored", r.id, orig)
		unthrottle(t, loaded)
		check(t, "restored twice", r.id, orig)
	}
}

func TestBrowserKeepsWhatItChangedItself(t *testing.T) {
	r := startRat(t)
	sys := needPin(t, r.id)
	browser := r.id
	browser.Name = "chrome.exe"
	write(t, r.id, settings{windows.IDLE_PRIORITY_CLASS, sys, ecoOn}) // a background tab
	th := capture(t, browser)
	if err := ApplyThrottle(th); err != nil {
		t.Fatal(err)
	}
	foreground := settings{windows.NORMAL_PRIORITY_CLASS, sys, ecoOff}
	write(t, r.id, foreground)
	unthrottle(t, th)
	check(t, "tab brought to the front meanwhile", r.id, foreground)
}

func TestBrowserLosesOldPin(t *testing.T) {
	r := startRat(t)
	sys := needPin(t, r.id)
	throttle(t, r.id) // record lost
	browser := r.id
	browser.Name = "msedge.exe"
	th := capture(t, browser)
	if err := ApplyThrottle(th); err != nil {
		t.Fatal(err)
	}
	check(t, "slowed", r.id, settings{windows.NORMAL_PRIORITY_CLASS, sys, ecoOn})
	unthrottle(t, th)
	check(t, "restored", r.id, settings{windows.NORMAL_PRIORITY_CLASS, sys, ecoDefault})
}

// Records written before EcoOnly existed pinned browsers too.
func TestUnthrottleBrowserFromOldRecord(t *testing.T) {
	r := startRat(t)
	needPin(t, r.id)
	before := read(t, r.id)
	throttle(t, r.id)
	var old Throttled
	b := fmt.Sprintf(`{"pid":%d,"created":%d,"name":"chrome.exe","priority":%d,"affinity":%d}`, r.id.PID, r.id.Created, before.priority, before.affinity)
	if err := json.Unmarshal([]byte(b), &old); err != nil {
		t.Fatal(err)
	}
	unthrottle(t, old)
	check(t, "restored", r.id, before)
}
