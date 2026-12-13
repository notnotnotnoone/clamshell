package tui

import "time"

const (
	drawerDuration = 220 * time.Millisecond
	lidStepDelay   = 80 * time.Millisecond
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
	if !a.active {
		return false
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
	if !l.active {
		return false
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
