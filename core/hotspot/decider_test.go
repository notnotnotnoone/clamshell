package hotspot

import (
	"slices"
	"testing"
	"time"

	"clamshell/core/netx"
)

func TestDecide(t *testing.T) {
	const weakDbm = -70
	cases := []struct {
		name string
		in   Input
		fail int
		want Decision
	}{
		{
			name: "healthy wifi silent",
			in:   Input{PingOK: true, SignalDbm: -55, HasNet: true},
			fail: 0,
			want: Silent,
		},
		{
			name: "healthy wifi even if hotspot visible silent",
			in:   Input{PingOK: true, SignalDbm: -55, HotspotVisible: true, HasNet: true},
			fail: 0,
			want: Silent,
		},
		{
			name: "single ping fail not enough when signal strong",
			in:   Input{PingOK: false, SignalDbm: -55, HotspotVisible: true, HasNet: true},
			fail: 1,
			want: Silent,
		},
		{
			name: "already on hotspot healthy silent",
			in:   Input{PingOK: true, SignalDbm: -75, OnHotspot: true, HotspotVisible: true, HasNet: true},
			fail: 0,
			want: Silent,
		},
		{
			name: "already on hotspot single ping fail silent",
			in:   Input{PingOK: false, SignalDbm: -80, OnHotspot: true, HasNet: false},
			fail: 1,
			want: Silent,
		},
		{
			name: "already on hotspot 2x ping fail reconnect",
			in:   Input{PingOK: false, SignalDbm: -65, OnHotspot: true, HasNet: false},
			fail: 2,
			want: Connect,
		},
		{
			name: "weak wifi with hotspot visible connects",
			in:   Input{PingOK: true, SignalDbm: -75, HotspotVisible: true, HasNet: true},
			fail: 0,
			want: Connect,
		},
		{
			name: "failing wifi with hotspot visible connects even offline",
			in:   Input{PingOK: false, SignalDbm: -60, HotspotVisible: true, HasNet: false},
			fail: 2,
			want: Connect,
		},
		{
			name: "weak wifi with hotspot missing and HasNet notifies",
			in:   Input{PingOK: true, SignalDbm: -75, HotspotVisible: false, HasNet: true},
			fail: 0,
			want: Notify,
		},
		{
			name: "failing wifi with hotspot missing and HasNet notifies",
			in:   Input{PingOK: false, SignalDbm: -80, HotspotVisible: false, HasNet: true},
			fail: 2,
			want: Notify,
		},
		{
			name: "dead offline with hotspot missing silent",
			in:   Input{PingOK: false, SignalDbm: -100, HotspotVisible: false, HasNet: false},
			fail: 5,
			want: Silent,
		},
		{
			name: "ethernet without wifi silent",
			in:   Input{PingOK: true, SignalDbm: netx.PctToDbm(0), HotspotVisible: true, HasNet: true},
			want: Silent,
		},
		{
			name: "scan blocked and offline connects blind",
			in:   Input{SignalDbm: -100, ScanBlocked: true},
			fail: 2,
			want: Connect,
		},
		{
			name: "scan blocked but only weak does not risk the connection",
			in:   Input{PingOK: true, SignalDbm: -80, ScanBlocked: true, HasNet: true},
			want: Notify,
		},
	}
	for _, c := range cases {
		if got := Decide(c.in, weakDbm, c.fail); got != c.want {
			t.Errorf("%s: want %s got %s", c.name, c.want, got)
		}
	}
}

var start = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

// run feeds one sample every 30 s and returns the seconds at which a Connect came out.
func run(l *Loop, samples int, sample func(i int) Input, look func() (bool, error)) (connects []int) {
	for i := range samples {
		if l.Step(start.Add(time.Duration(i)*30*time.Second), sample(i), look) == Connect {
			connects = append(connects, i*30)
		}
	}
	return connects
}

func always(in Input) func(int) Input { return func(int) Input { return in } }
func inRange() (bool, error)          { return true, nil }

func TestLoopBacksOffWhenJoiningFails(t *testing.T) {
	weak := Input{PingOK: true, SignalDbm: -80, HasNet: true}
	got := run(&Loop{WeakDbm: -70}, 100, always(weak), inRange)
	// 2, 4, 8, 15 minutes apart, never sooner.
	if want := []int{30, 150, 390, 870, 1770, 2670}; !slices.Equal(got, want) {
		t.Fatalf("connects at %v, want %v", got, want)
	}
}

func TestLoopDoesNotBounceWhenWindowsSwitchesBack(t *testing.T) {
	bounce := func(i int) Input {
		return Input{PingOK: true, SignalDbm: -80, HasNet: true, OnHotspot: i%4 == 2}
	}
	if got := run(&Loop{WeakDbm: -70}, 40, bounce, inRange); len(got) > 4 {
		t.Fatalf("bounced %d times in 20 minutes: %v", len(got), got)
	}
}

func TestLoopIgnoresOneWeakSample(t *testing.T) {
	flicker := func(i int) Input { return Input{PingOK: true, SignalDbm: -69 - i%2*5, HasNet: true} }
	looks := 0
	got := run(&Loop{WeakDbm: -70}, 50, flicker, func() (bool, error) { looks++; return true, nil })
	if len(got) != 0 || looks != 0 {
		t.Fatalf("connects %v after %d scans", got, looks)
	}
}

func TestLoopQuietSpellResetsBackoff(t *testing.T) {
	bad := Input{SignalDbm: -60, HasNet: true}
	good := Input{PingOK: true, SignalDbm: -60, HasNet: true}
	got := run(&Loop{WeakDbm: -70}, 72, func(i int) Input {
		if i < 10 || i >= 60 {
			return bad
		}
		return good
	}, inRange)
	if want := []int{30, 150, 1830, 1950}; !slices.Equal(got, want) {
		t.Fatalf("connects at %v, want %v", got, want)
	}
}

func TestLoopNotifiesWhenHotspotMissing(t *testing.T) {
	l := &Loop{WeakDbm: -70}
	weak := Input{PingOK: true, SignalDbm: -80, HasNet: true}
	gone := func() (bool, error) { return false, nil }
	l.Step(start, weak, gone)
	if d := l.Step(start.Add(30*time.Second), weak, gone); d != Notify {
		t.Fatalf("got %s", d)
	}
}

func TestLoopEthernetNeverScans(t *testing.T) {
	run(&Loop{WeakDbm: -70}, 10, always(Input{PingOK: true, SignalDbm: -100, HasNet: true}), func() (bool, error) {
		t.Fatal("scanned on healthy ethernet")
		return false, nil
	})
}

func TestHealth(t *testing.T) {
	const phone = "Daniel\u2019s iPhone"
	for _, c := range []struct {
		target, ssid string
		pct          int
		visible      bool
		want         string
	}{
		{"", "Home", 90, false, "off"},
		{"  ", "", 0, false, "off"},
		{phone, "Daniel's iPhone", 90, false, "ok"},
		{phone, phone, 30, true, "weak"},
		{phone, "Home", 90, true, "ok"},
		{phone, "Home", 90, false, "missing"},
		{phone, "", 0, false, "missing"},
	} {
		if got := Health(c.target, c.ssid, c.pct, c.visible, -70); got != c.want {
			t.Errorf("Health(%q, %q, %d, %v) = %s, want %s", c.target, c.ssid, c.pct, c.visible, got, c.want)
		}
	}
}
