package tui

import (
	"math"
	"time"
)

const (
	drawerDuration = 220 * time.Millisecond
	lidStepDelay   = 80 * time.Millisecond
	pulseDuration  = 280 * time.Millisecond
	rippleDuration = 460 * time.Millisecond
)

func CubicOut(t float64) float64 {
	if t <= 0 {
		return 0
	}
	if t >= 1 {
		return 1
	}
	inv := 1 - t
	return 1 - inv*inv*inv
}

type DrawerAnim struct {
	open   bool
	raw    float64
	active bool
}

func (a *DrawerAnim) Open() bool { return a.open }

func (a *DrawerAnim) SetOpen(open bool) {
	if a.open == open && !a.active {
		return
	}
	a.open = open
	a.active = true
}

func (a *DrawerAnim) Active() bool { return a.active }

func (a *DrawerAnim) Progress() float64 {
	return CubicOut(a.raw)
}

func (a *DrawerAnim) Step(dt time.Duration) bool {
	if !a.active || dt <= 0 {
		return a.active
	}
	delta := float64(dt) / float64(drawerDuration)
	if a.open {
		a.raw += delta
		if a.raw >= 1 {
			a.raw = 1
			a.active = false
		}
	} else {
		a.raw -= delta
		if a.raw <= 0 {
			a.raw = 0
			a.active = false
		}
	}
	return a.active
}

type LidAnim struct {
	frame   int
	target  int
	active  bool
	elapsed time.Duration
}

func (l *LidAnim) Frame() int   { return l.frame }
func (l *LidAnim) Active() bool { return l.active }

func (l *LidAnim) Snap(frame int) {
	if frame < 0 {
		frame = 0
	}
	if frame > 3 {
		frame = 3
	}
	l.frame = frame
	l.target = frame
	l.active = false
	l.elapsed = 0
}

func (l *LidAnim) Close() {
	l.target = 3
	l.active = l.frame != 3
	l.elapsed = 0
}

func (l *LidAnim) Open() {
	l.target = 0
	l.active = l.frame != 0
	l.elapsed = 0
}

func (l *LidAnim) Step(dt time.Duration) bool {
	if !l.active || dt <= 0 {
		return l.active
	}
	l.elapsed += dt
	for l.elapsed >= lidStepDelay && l.active {
		l.elapsed -= lidStepDelay
		if l.frame < l.target {
			l.frame++
		} else if l.frame > l.target {
			l.frame--
		}
		if l.frame == l.target {
			l.active = false
		}
	}
	return l.active
}

type BreathAnim struct {
	phase int
}

func (b *BreathAnim) Phase() int { return b.phase }
func (b *BreathAnim) Step()      { b.phase = (b.phase + 1) % 3 }

// RippleState is a read-only snapshot passed into the scene renderer.
type RippleState struct {
	Active     bool
	FromTheme  Theme
	ToTheme    Theme
	Pulse      float64 // [0, 1] brightness pulse during the 2-pulse pre-wave
	RadiusNorm float64 // [0, 1.25] normalized radial expansion (0 during pulse phase)
}

// RippleAnim drives the 2-pulse + radial-wave shutdown/wake gradient transition.
type RippleAnim struct {
	active  bool
	elapsed time.Duration
	from    Theme
	to      Theme
}

func (r *RippleAnim) Trigger(from, to Theme) {
	r.from = from
	r.to = to
	r.elapsed = 0
	r.active = true
}

func (r RippleAnim) Active() bool { return r.active }

func (r *RippleAnim) Step(dt time.Duration) bool {
	if !r.active || dt <= 0 {
		return r.active
	}
	r.elapsed += dt
	if r.elapsed >= pulseDuration+rippleDuration {
		r.active = false
	}
	return r.active
}

func (r *RippleAnim) State() RippleState {
	if !r.active {
		return RippleState{}
	}
	if r.elapsed < pulseDuration {
		t := float64(r.elapsed) / float64(pulseDuration)
		// Two crisp pulses: sin^2(2 * pi * t) peaks twice at t=0.25 and t=0.75.
		s := math.Sin(2 * math.Pi * t)
		return RippleState{
			Active:     true,
			FromTheme:  r.from,
			ToTheme:    r.to,
			Pulse:      s * s,
			RadiusNorm: 0,
		}
	}
	t := float64(r.elapsed-pulseDuration) / float64(rippleDuration)
	return RippleState{
		Active:     true,
		FromTheme:  r.from,
		ToTheme:    r.to,
		Pulse:      0,
		RadiusNorm: CubicOut(t) * 1.25,
	}
}
