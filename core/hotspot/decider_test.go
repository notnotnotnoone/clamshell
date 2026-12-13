package hotspot

import "testing"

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
	}
	for _, c := range cases {
		if got := Decide(c.in, weakDbm, c.fail); got != c.want {
			t.Errorf("%s: want %s got %s", c.name, c.want, got)
		}
	}
}
