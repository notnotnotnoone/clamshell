package tui

import (
	"testing"
	"time"
)

func TestCubicOutBounds(t *testing.T) {
	if CubicOut(-0.5) != 0 {
		t.Fatalf("expected 0 for negative t")
	}
	if CubicOut(0) != 0 {
		t.Fatalf("expected 0 at t=0")
	}
	if CubicOut(1) != 1 {
		t.Fatalf("expected 1 at t=1")
	}
	if CubicOut(1.5) != 1 {
		t.Fatalf("expected 1 for t>1")
	}
	mid := CubicOut(0.5)
	if mid <= 0.5 || mid >= 1.0 {
		t.Fatalf("expected ease-out midpoint in (0.5, 1.0), got %f", mid)
	}
}

func TestDrawerAnimSettlesAndStopsTicking(t *testing.T) {
	var a DrawerAnim
	if a.Active() {
		t.Fatal("new DrawerAnim should be idle")
	}
	a.SetOpen(true)
	if !a.Active() {
		t.Fatal("expected DrawerAnim active after SetOpen(true)")
	}
	ticks := 0
	for a.Active() && ticks < 50 {
		a.Step(33 * time.Millisecond)
		ticks++
	}
	if a.Active() {
		t.Fatal("DrawerAnim failed to settle within 50 ticks")
	}
	if a.Progress() != 1.0 {
		t.Fatalf("expected settled progress 1.0, got %f", a.Progress())
	}

	a.SetOpen(false)
	for a.Active() && ticks < 100 {
		a.Step(33 * time.Millisecond)
		ticks++
	}
	if a.Active() || a.Progress() != 0.0 {
		t.Fatalf("expected settled closed (active=%v progress=%f)", a.Active(), a.Progress())
	}
}

func TestLidAnimCloseAndOpen(t *testing.T) {
	var l LidAnim
	l.Snap(0)
	l.Close()
	if !l.Active() {
		t.Fatal("expected LidAnim active on Close")
	}
	for i := 0; i < 20 && l.Active(); i++ {
		l.Step(80 * time.Millisecond)
	}
	if l.Active() || l.Frame() != 3 {
		t.Fatalf("expected settled shut frame 3, got frame=%d active=%v", l.Frame(), l.Active())
	}

	l.Open()
	for i := 0; i < 20 && l.Active(); i++ {
		l.Step(80 * time.Millisecond)
	}
	if l.Active() || l.Frame() != 0 {
		t.Fatalf("expected settled open frame 0, got frame=%d active=%v", l.Frame(), l.Active())
	}
}

func TestRippleAnimPulsesThenExpandsAndSettles(t *testing.T) {
	var r RippleAnim
	r.Trigger(ThemeForMode("normal"), ThemeForMode("coma"))
	if !r.Active() {
		t.Fatal("expected RippleAnim active after Trigger")
	}

	// Early step is in pulse phase (RadiusNorm == 0, Pulse > 0).
	r.Step(70 * time.Millisecond)
	st := r.State()
	if !st.Active || st.RadiusNorm != 0 || st.Pulse <= 0 {
		t.Fatalf("expected active pulse phase, got %+v", st)
	}

	// Mid expansion phase has RadiusNorm > 0.
	r.Step(350 * time.Millisecond)
	st = r.State()
	if !st.Active || st.RadiusNorm <= 0 {
		t.Fatalf("expected active radial expansion phase, got %+v", st)
	}

	// After full duration, settles and stops ticking.
	for i := 0; i < 30 && r.Active(); i++ {
		r.Step(33 * time.Millisecond)
	}
	if r.Active() {
		t.Fatal("expected RippleAnim to settle and stop ticking")
	}
}
