package host

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"clamshell/core/auto"
	"clamshell/core/lid"
	"clamshell/core/session"
	"clamshell/core/state"
)

// laptop is a fake machine. The host runs for real on its own goroutine, driven only by events.
type laptop struct {
	t  *testing.T
	mu sync.Mutex

	lidOpen, onAC, external, agent, auto bool
	pct                                  int
	coma, deep, awake, recover, held     bool
	saver, display                       bool
	enterErr                             error
	enterGate                            chan struct{} // when set, Enter waits for it
	enters, thaws                        int
	sleeps                               []string
	results                              []error
	acks                                 int
	asked                                bool // an enter request waits
	stuck                                int  // so many thaws fail and leave the session behind
	background                           int
	clock                                time.Time
	logs                                 []string

	host                      *Host
	lid                       chan lid.Event
	enter, thaw, stop, reload chan struct{}
	tick                      chan time.Time
	done                      chan struct{}
}

func (l *laptop) with(f func()) { l.mu.Lock(); defer l.mu.Unlock(); f() }

func (l *laptop) Enter(int, string) (session.Report, error) {
	var gate chan struct{}
	l.with(func() { l.enters++; gate = l.enterGate })
	if gate != nil {
		<-gate
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.host.Aborted() {
		return session.Report{}, session.ErrAborted
	}
	if l.enterErr != nil {
		return session.Report{}, l.enterErr
	}
	l.coma = true
	return session.Report{Frozen: 3}, nil
}

func (l *laptop) Thaw() (session.Report, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.thaws++
	if l.stuck > 0 {
		l.stuck--
		return session.Report{}, session.ErrIncomplete
	}
	l.coma, l.deep = false, false
	return session.Report{}, nil
}

func (l *laptop) Recover() (bool, error) { return false, nil }

func (l *laptop) SetDeep(deep bool, _ int) error { l.with(func() { l.deep = deep }); return nil }

func (l *laptop) Current() (state.File, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return state.File{}, l.coma
}

func (l *laptop) Sync(want bool) error { l.with(func() { l.held = want }); return nil }
func (l *laptop) Disarm() error        { return l.Sync(false) }
func (l *laptop) Held() (auto.Armed, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return auto.Armed{DC: auto.LidSleep}, l.held
}

// newLaptop is open, on battery, with an agent running and Auto on.
func newLaptop(t *testing.T) *laptop {
	l := &laptop{t: t, lidOpen: true, agent: true, auto: true, pct: 80, clock: time.Unix(1_800_000_000, 0),
		lid: make(chan lid.Event), enter: make(chan struct{}),
		thaw: make(chan struct{}), stop: make(chan struct{}), reload: make(chan struct{}),
		tick: make(chan time.Time), done: make(chan struct{})}
	get := func(b *bool) func() bool {
		return func() bool { l.mu.Lock(); defer l.mu.Unlock(); return *b }
	}
	l.host = &Host{
		Session: l, Hold: l,
		Settings: func() Settings {
			return Settings{CPUComa: 25, CPUDeep: 15, BatteryDeep: 20, BatteryCritical: 10}
		},
		Auto: get(&l.auto), Lid: l.lid,
		LidOpen: func() (bool, bool) { return get(&l.lidOpen)(), true },
		Ack:     func() { l.with(func() { l.acks++ }) },
		TakeRequest: func() (bool, bool) {
			l.mu.Lock()
			defer l.mu.Unlock()
			ok := l.asked
			l.asked = false
			return false, ok
		},
		EnterReq: l.enter, ThawReq: l.thaw, StopReq: l.stop, ReloadReq: l.reload,
		Battery: func() (int, bool, bool) {
			l.mu.Lock()
			defer l.mu.Unlock()
			return l.pct, l.onAC, true
		},
		External:       get(&l.external),
		Agents:         func() (bool, error) { return get(&l.agent)(), nil },
		KeepAwake:      func(on bool) { l.with(func() { l.awake = on }) },
		KeepDisplay:    func(on bool) error { l.with(func() { l.display = on }); return nil },
		Saver:          get(&l.saver),
		RecoverOnLogin: func(on bool) { l.with(func() { l.recover = on }) },
		PowerDown: func(critical bool, action uint32) {
			l.with(func() { l.sleeps = append(l.sleeps, fmt.Sprintf("critical=%v action=%d", critical, action)) })
		},
		Background: func(ctx context.Context, _ bool, _ func() bool) {
			l.with(func() { l.background++ })
			<-ctx.Done()
			l.with(func() { l.background-- })
		},
		EnterResult: func(err error) { l.with(func() { l.results = append(l.results, err) }) },
		Log:         func(f string, a ...any) { l.with(func() { l.logs = append(l.logs, fmt.Sprintf(f, a...)) }) },
		now:         func() time.Time { l.mu.Lock(); defer l.mu.Unlock(); return l.clock },
		tick:        l.tick,
	}
	return l
}

func (l *laptop) run(enterNow bool) *laptop {
	l.asked = enterNow
	go func() { l.host.Run(); close(l.done) }()
	l.t.Cleanup(func() {
		select {
		case l.stop <- struct{}{}:
			<-l.done
		case <-l.done:
		}
		l.normal("after the host ended")
	})
	return l
}

// settle returns once the host handled everything sent so far, including an Enter in progress.
func (l *laptop) settle() {
	l.t.Helper()
	for range 4 {
		select {
		case l.reload <- struct{}{}:
		case <-l.done:
			return
		case <-time.After(5 * time.Second):
			l.t.Fatal("host is stuck")
		}
		time.Sleep(2 * time.Millisecond)
	}
}

func (l *laptop) shut() {
	l.with(func() { l.lidOpen = false })
	l.lid <- lid.Event{Kind: lid.LidClosed}
	l.settle()
}

func (l *laptop) open() {
	l.with(func() { l.lidOpen = true })
	l.lid <- lid.Event{Kind: lid.LidOpened}
	l.settle()
}

// pass lets d go by with a tick every 5 seconds.
func (l *laptop) pass(d time.Duration) {
	for ; d > 0; d -= tickEvery {
		l.with(func() { l.clock = l.clock.Add(tickEvery) })
		select {
		case l.tick <- time.Time{}:
		case <-l.done:
			return
		}
	}
	l.settle()
}

func (l *laptop) inComa(want bool, when string) {
	l.t.Helper()
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.coma != want || l.awake != want || l.recover != want {
		l.t.Fatalf("%s: coma=%v awake=%v recover=%v, want all %v", when, l.coma, l.awake, l.recover, want)
	}
}

func (l *laptop) normal(when string) {
	l.t.Helper()
	l.inComa(false, when)
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.held {
		l.t.Fatalf("%s: lid action is still held", when)
	}
}

func (l *laptop) slept(want ...string) {
	l.t.Helper()
	l.mu.Lock()
	defer l.mu.Unlock()
	if fmt.Sprint(l.sleeps) != fmt.Sprint(want) {
		l.t.Fatalf("sleeps = %v, want %v", l.sleeps, want)
	}
}

func TestCloseAndOpenLid(t *testing.T) {
	l := newLaptop(t).run(false)
	for range 3 {
		l.shut()
		l.inComa(true, "lid shut")
		l.pass(10 * time.Minute)
		l.inComa(true, "in the bag")
		l.open()
		l.inComa(false, "lid open")
		l.pass(time.Minute)
		l.inComa(false, "in use")
	}
	l.slept()
}

func TestLidOpenedWhileStillEntering(t *testing.T) {
	l := newLaptop(t)
	l.enterGate = make(chan struct{})
	l.run(false)
	l.with(func() { l.lidOpen = false })
	l.lid <- lid.Event{Kind: lid.LidClosed}
	l.with(func() { l.lidOpen = true })
	l.lid <- lid.Event{Kind: lid.LidOpened}
	close(l.enterGate)
	l.settle()
	l.inComa(false, "peeked under the lid")
}

func TestThawedByHandStaysThawed(t *testing.T) {
	l := newLaptop(t).run(false)
	l.shut()
	l.thaw <- struct{}{}
	l.settle()
	l.pass(10 * time.Minute)
	l.inComa(false, "thawed with the lid still shut")
	l.open()
	l.shut()
	l.inComa(true, "next close")
}

// A thaw that reached the state directly, without a signal, must count as the user's wish too.
func TestThawedBehindTheHostsBack(t *testing.T) {
	l := newLaptop(t).run(false)
	l.shut()
	l.with(func() { l.coma = false })
	l.pass(time.Minute)
	l.inComa(false, "thawed by another process")
}

func TestStaysAwakeWhenItShould(t *testing.T) {
	for name, set := range map[string]func(*laptop){
		"plugged in": func(l *laptop) { l.onAC = true },
		"docked":     func(l *laptop) { l.external = true },
		"auto off":   func(l *laptop) { l.auto = false },
	} {
		t.Run(name, func(t *testing.T) {
			l := newLaptop(t)
			l.run(false)
			l.with(func() { set(l) })
			select {
			case l.lid <- lid.Event{Kind: lid.LidClosed}:
			case l.reload <- struct{}{}:
			case <-l.done: // Auto off: the host leaves
			}
			l.settle()
			l.inComa(false, name)
			l.slept()
		})
	}
}

// notEntering returns the log lines that explain why a shut lid did not enter Coma.
func (l *laptop) notEntering() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	var out []string
	for _, s := range l.logs {
		if strings.HasPrefix(s, "not entering Coma") {
			out = append(out, s)
		}
	}
	return out
}

func TestLogSaysWhyTheLidDidNothing(t *testing.T) {
	for want, set := range map[string]func(*laptop){
		"not entering Coma (lid-closed): plugged in":                                 func(l *laptop) { l.onAC = true },
		"not entering Coma (lid-closed): external display attached":                  func(l *laptop) { l.external = true },
		"not entering Coma (lid-closed): no agent seen":                              func(l *laptop) { l.agent = false },
		"not entering Coma (lid-closed): battery at 10%, at or below critical (10%)": func(l *laptop) { l.pct = 10 },
	} {
		t.Run(want, func(t *testing.T) {
			l := newLaptop(t)
			set(l)
			l.run(false)
			l.settle()
			l.shut()
			l.inComa(false, want)
			if got := l.notEntering(); fmt.Sprint(got) != fmt.Sprint([]string{want}) {
				t.Fatalf("log = %q, want %q", got, want)
			}
		})
	}
}

func TestLogStaysQuietWhenTheLidWorks(t *testing.T) {
	l := newLaptop(t).run(false)
	l.pass(time.Minute)
	l.shut()
	l.inComa(true, "lid shut")
	l.pass(time.Minute)
	if got := l.notEntering(); len(got) != 0 {
		t.Fatalf("log = %q, want nothing", got)
	}
}

func TestLogSaysWhyAfterAHandThaw(t *testing.T) {
	l := newLaptop(t).run(false)
	l.settle()
	l.shut()
	l.thaw <- struct{}{}
	l.settle()
	l.with(func() { l.onAC = true })
	l.lid <- lid.Event{Kind: lid.PowerSource}
	l.settle()
	l.with(func() { l.onAC = false })
	l.lid <- lid.Event{Kind: lid.PowerSource}
	l.settle()
	want := []string{"not entering Coma (power): plugged in", "not entering Coma (power): thawed by hand, waits for the next close"}
	if got := l.notEntering(); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("log = %q, want %q", got, want)
	}
}

func TestUnpluggedInTheDockThenBagged(t *testing.T) {
	l := newLaptop(t)
	l.onAC, l.external = true, true
	l.run(false)
	l.shut()
	l.with(func() { l.external = false })
	l.pass(5 * time.Second)
	l.inComa(false, "still plugged in")
	l.with(func() { l.onAC = false })
	l.lid <- lid.Event{Kind: lid.PowerSource}
	l.settle()
	l.inComa(true, "unplugged with the lid shut")
	l.with(func() { l.external = true })
	l.pass(5 * time.Second)
	l.inComa(false, "docked again")
}

func TestNoAgentMeansSleep(t *testing.T) {
	l := newLaptop(t).run(false)
	l.settle()
	l.with(func() { l.agent = false }) // exits just before the lid shuts, while the lid is still held
	l.shut()
	l.inComa(false, "nothing to keep awake for")
	l.slept("critical=false action=1")
}

func TestAgentEndsInTheBag(t *testing.T) {
	l := newLaptop(t).run(false)
	l.shut()
	l.with(func() { l.agent = false })
	l.pass(2 * time.Minute)
	l.with(func() { l.agent = true }) // it only restarted
	l.pass(10 * time.Minute)
	l.inComa(true, "agent is back")
	l.with(func() { l.agent = false })
	l.pass(6 * time.Minute)
	l.inComa(false, "agent is gone")
	l.slept("critical=false action=1")
	l.with(func() { l.agent = true })
	l.pass(10 * time.Minute)
	l.inComa(false, "a brief wake in the bag")
	l.slept("critical=false action=1")
	l.open()
	l.shut()
	l.inComa(true, "next close")
}

func TestBatteryRunsDown(t *testing.T) {
	l := newLaptop(t).run(false)
	l.shut()
	at := func(pct int, wantDeep bool) {
		t.Helper()
		l.with(func() { l.pct = pct })
		l.pass(5 * time.Second)
		l.with(func() {
			if l.deep != wantDeep {
				t.Fatalf("%d%%: deep=%v", pct, l.deep)
			}
		})
	}
	at(21, false)
	at(20, true)
	at(22, true)
	at(23, false)
	at(15, true)
	l.with(func() { l.onAC = true })
	at(16, false)
	l.with(func() { l.onAC = false })
	at(11, true)
	l.with(func() { l.pct = 10 })
	l.pass(time.Minute)
	l.inComa(false, "critical")
	l.slept("critical=true action=1")
}

func TestLowBatteryWhilePluggedInIsNoReasonToSleep(t *testing.T) {
	l := newLaptop(t).run(false)
	l.shut()
	l.with(func() { l.pct, l.onAC = 5, true })
	l.pass(time.Minute)
	l.inComa(true, "charging in the bag")
	l.slept()
}

func TestEnterByHandWithLidOpen(t *testing.T) {
	l := newLaptop(t)
	l.auto = false
	l.agent = false
	l.run(true)
	l.settle()
	l.pass(10 * time.Minute)
	l.inComa(true, "entered by hand")
	l.shut()
	l.pass(10 * time.Minute)
	l.inComa(true, "no agent, but the user asked for it")
	l.with(func() { l.lidOpen = true })
	l.lid <- lid.Event{Kind: lid.LidOpened}
	select {
	case <-l.done: // nothing left to do without Auto
	case <-time.After(5 * time.Second):
		t.Fatal("one-shot host did not leave")
	}
	if len(l.results) != 1 || l.results[0] != nil {
		t.Fatalf("results = %v", l.results)
	}
}

func TestEnterFails(t *testing.T) {
	l := newLaptop(t)
	l.enterErr = errors.New("no plan")
	l.auto = false
	l.run(true)
	<-l.done
	if len(l.results) != 1 || l.results[0] == nil {
		t.Fatalf("results = %v", l.results)
	}
}

func TestEnterFailsInTheBag(t *testing.T) {
	l := newLaptop(t)
	l.enterErr = errors.New("no plan")
	l.run(false)
	l.with(func() { l.lidOpen = false })
	l.settle()
	l.with(func() {
		if len(l.sleeps) == 0 {
			t.Fatal("stays awake in the bag")
		}
	})
}

func TestRefusesFlatBattery(t *testing.T) {
	l := newLaptop(t)
	l.pct = 9
	l.auto = false
	l.run(true)
	<-l.done
	if l.enters != 0 || len(l.results) != 1 || l.results[0] == nil {
		t.Fatalf("enters=%d results=%v", l.enters, l.results)
	}
}

func TestShutdownThatIsCancelled(t *testing.T) {
	l := newLaptop(t).run(false)
	l.shut()
	l.lid <- lid.Event{Kind: lid.SessionEnding}
	l.settle()
	l.normal("while Windows shuts down")
	l.with(func() {
		if l.acks != 1 {
			t.Fatalf("acks = %d", l.acks)
		}
	})
	l.pass(2 * time.Minute)
	l.inComa(true, "shutdown was cancelled, lid still shut")
}

func TestAutoTurnedOffDuringComa(t *testing.T) {
	l := newLaptop(t).run(false)
	l.shut()
	l.with(func() { l.auto = false })
	l.settle()
	l.inComa(true, "it ends with the lid, not in the bag")
	l.with(func() { l.lidOpen = true })
	l.lid <- lid.Event{Kind: lid.LidOpened}
	<-l.done
}

func TestBackgroundEndsWithComa(t *testing.T) {
	l := newLaptop(t).run(false)
	l.shut()
	l.open()
	time.Sleep(10 * time.Millisecond)
	l.with(func() {
		if l.background != 0 {
			t.Fatal("hotspot and reaper still run after the thaw")
		}
	})
}

func TestAwakeRequest(t *testing.T) {
	var a Awake
	for _, on := range []bool{true, true, false, false, true, false} {
		if err := a.Set(on); err != nil {
			t.Fatal(err)
		}
		if on {
			if err := a.SetDisplay(true); err != nil {
				t.Fatal(err)
			}
			if err := a.SetDisplay(false); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func TestHoldsDisplayOnlyWhenWindowsSaverWouldSuspend(t *testing.T) {
	l := newLaptop(t)
	l.pct = 40
	l.run(false)
	l.shut()
	l.inComa(true, "normal coma")
	if got := l.displayHeld(); got {
		t.Fatal("display held at 40% without energy saver")
	}
	l.with(func() { l.pct = 20 })
	l.pass(tickEvery)
	if got := l.displayHeld(); !got {
		t.Fatal("display not held at deep Coma battery level")
	}
	l.with(func() { l.pct = 80 })
	l.pass(tickEvery)
	if got := l.displayHeld(); got {
		t.Fatal("display still held after battery recovered")
	}
	l.with(func() { l.saver = true })
	l.pass(tickEvery)
	if got := l.displayHeld(); !got {
		t.Fatal("display not held while energy saver is on")
	}
	l.open()
	l.inComa(false, "lid open")
	if got := l.displayHeld(); got {
		t.Fatal("display still held after thaw")
	}
}

func (l *laptop) displayHeld() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.display
}

// The bug that made Coma come back: a signal sent before a thaw arrives after it.
func TestLateEnterSignalDoesNothing(t *testing.T) {
	l := newLaptop(t).run(true)
	l.settle()
	l.inComa(true, "asked for")
	l.thaw <- struct{}{}
	l.enter <- struct{}{} // its request was taken long ago
	l.settle()
	l.pass(time.Minute)
	l.inComa(false, "after the thaw")
	if l.enters != 1 {
		t.Fatalf("entered %d times", l.enters)
	}
}

func TestStuckThawIsRetriedWithAutoOff(t *testing.T) {
	l := newLaptop(t)
	l.auto = false
	l.run(true)
	l.settle()
	l.with(func() { l.stuck = 3 })
	l.open()
	select {
	case <-l.done:
		t.Fatal("the host left with the thaw unfinished")
	default:
	}
	l.pass(time.Minute)
	<-l.done
	l.normal("after the retries")
}

// A record that cannot be deleted names the living host, so only the host itself can clear it.
func TestLeftoverOfThisHostDoesNotBlockEnter(t *testing.T) {
	l := newLaptop(t).run(true)
	l.settle()
	l.with(func() { l.stuck = 1 })
	l.thaw <- struct{}{}
	l.with(func() { l.asked = true })
	l.enter <- struct{}{}
	l.settle()
	l.inComa(true, "asked again")
	if l.thaws != 2 || l.enters != 2 {
		t.Fatalf("thaws=%d enters=%d", l.thaws, l.enters)
	}
}
