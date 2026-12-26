package lid

import (
	"sync/atomic"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	procSendMessageW    = user32.NewProc("SendMessageW")
	procIsWindowVisible = user32.NewProc("IsWindowVisible")
)

func want(t *testing.T, got Event, kind Kind) {
	t.Helper()
	if got.Kind != kind || got.Initial {
		t.Fatalf("got %v (initial=%v), want %v", got.Kind, got.Initial, kind)
	}
}

func recv(t *testing.T, w *Watcher) Event {
	t.Helper()
	select {
	case ev, ok := <-w.Events():
		if !ok {
			t.Fatal("events closed")
		}
		return ev
	case <-time.After(3 * time.Second):
		t.Fatal("no event")
	}
	return Event{}
}

// recvKind skips real notifications of other kinds, such as this machine's
// charger being plugged in during the test.
func recvKind(t *testing.T, w *Watcher, kind Kind) Event {
	t.Helper()
	for {
		if ev := recv(t, w); ev.Kind == kind {
			return ev
		}
	}
}

func send(w *Watcher, message uint32, wParam, lParam uintptr) uintptr {
	r, _, _ := procSendMessageW.Call(w.hwnd, uintptr(message), wParam, lParam)
	return r
}

func sendSetting(w *Watcher, guid windows.GUID, v uint32) {
	p := &powerSetting{Setting: guid, DataLength: 4, Data: v}
	procSendMessageW.Call(w.hwnd, wmPowerBroadcast, pbtPowerSettingChange, uintptr(unsafe.Pointer(p)))
}

// startSettled returns a running watcher whose real initial lid state, if this
// machine has one, has been read.
func startSettled(t *testing.T, hold time.Duration) (w *Watcher, open, known bool) {
	t.Helper()
	w, err := start(hold)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(w.Stop)
	for {
		select {
		case ev := <-w.Events():
			if !ev.Initial {
				t.Fatalf("first events must be initial, got %+v", ev)
			}
		case <-time.After(300 * time.Millisecond):
			open, known = w.LidOpen()
			return w, open, known
		}
	}
}

func TestLidTransitions(t *testing.T) {
	for _, open := range []bool{true, false} {
		var s state
		first := s.lid(open)
		if !first.Initial || (first.Kind == LidOpened) != open {
			t.Fatalf("initial open=%v: %+v", open, first)
		}
		want(t, s.lid(open), 0)
		for range 3 {
			next := map[bool]Kind{true: LidOpened, false: LidClosed}
			want(t, s.lid(!open), next[!open])
			want(t, s.lid(!open), 0)
			want(t, s.lid(open), next[open])
		}
	}
}

func TestUserBack(t *testing.T) {
	var s state
	now := uint32(1000)
	// Someone is always touching the machine here.
	screen := func(v uint32) Event {
		now += 10
		s.screen(v, now)
		return s.input(now + 5)
	}
	screen(screenOff)
	want(t, screen(screenOn), 0) // lid state unknown

	s.lid(true)
	want(t, screen(screenOn), 0)
	for range 2 {
		want(t, screen(2), 0)
		want(t, screen(screenOff), 0)
		want(t, screen(2), 0)
		want(t, screen(screenOn), UserBack)
		want(t, screen(screenOn), 0)
	}

	// The screen may go off before or after the lid event, and on before or after.
	screen(screenOff)
	s.lid(false)
	screen(screenOff)
	want(t, screen(screenOn), 0) // blinks with the lid shut
	screen(screenOff)
	want(t, s.lid(true), LidOpened)
	want(t, screen(screenOn), 0) // LidOpened already said it

	// A past lid close must not disable UserBack for good.
	screen(screenOff)
	want(t, s.lid(true), 0) // re-broadcast on resume is not a transition
	want(t, screen(screenOn), UserBack)
}

func TestUserBackNeedsInput(t *testing.T) {
	// The second start makes the tick count wrap while the screen is off.
	for _, off := range []uint32{100_000, 0xFFFFFFFF - 20} {
		var s state
		s.lid(true)
		blink := func() {
			s.screen(screenOff, off)
			s.screen(screenOn, off+5000)
		}

		// A notification lights the screen, then it goes dark again.
		blink()
		want(t, s.input(off-60_000), 0)
		want(t, s.input(off), 0)
		s.screen(screenOff, off+9000)
		want(t, s.input(off+9500), 0) // still dark

		// The power button gives no input; the first key press comes later.
		blink()
		want(t, s.input(off-60_000), 0)
		s.screen(2, off+6000)
		want(t, s.input(off+7000), UserBack)
		want(t, s.input(off+8000), 0)

		// Input slightly before the screen lights is what lit it.
		blink()
		want(t, s.input(off+4990), UserBack)

		// The lid takes over while waiting.
		blink()
		want(t, s.lid(false), LidClosed)
		want(t, s.input(off+7000), 0)
	}
}

// fakeInput replaces the real keyboard and mouse. Call it before starting a watcher.
func fakeInput(t *testing.T) *atomic.Uint32 {
	var last atomic.Uint32
	last.Store(tick() - 60_000)
	old := lastInput
	lastInput = last.Load
	t.Cleanup(func() { lastInput = old })
	return &last
}

func TestUserBackWaitsForInput(t *testing.T) {
	last := fakeInput(t)
	w, _, _ := startSettled(t, sessionHold)
	sendSetting(w, guidLidSwitch, 0)
	sendSetting(w, guidLidSwitch, 1)
	recvKind(t, w, LidOpened)
	sendSetting(w, guidConsoleScreen, screenOff)
	sendSetting(w, guidConsoleScreen, screenOn)
	quiet := time.After(3 * inputTimerMs * time.Millisecond)
	for waiting := true; waiting; {
		select {
		case ev := <-w.Events():
			if ev.Kind == UserBack {
				t.Fatal("nobody touched anything")
			}
		case <-quiet:
			waiting = false
		}
	}
	last.Store(tick() + 1000)
	recvKind(t, w, UserBack)
}

func TestLastInputLive(t *testing.T) {
	last, now := lastInput(), tick()
	if int32(now-last) < 0 {
		t.Fatalf("last input %d is later than now %d", last, now)
	}
	t.Logf("live: last input %d ms ago", now-last)
}

func TestPowerSourceAndSleep(t *testing.T) {
	var s state
	if ev := s.powerSource(0); ev != (Event{PowerSource, true}) {
		t.Fatalf("got %+v", ev)
	}
	want(t, s.powerSource(0), 0)
	want(t, s.powerSource(1), PowerSource)

	want(t, s.wake(), 0)
	want(t, s.sleep(), Suspending)
	want(t, s.sleep(), 0)
	want(t, s.wake(), Resumed)
	want(t, s.wake(), 0)
	want(t, s.sleep(), Suspending)
}

func TestSlowReceiverLosesNothing(t *testing.T) {
	w := newWatcher(sessionHold)
	defer w.Stop()
	const flaps = 5000
	for i := range flaps {
		w.setting(guidLidSwitch, uint32(i%2))
	}
	if open, known := w.LidOpen(); !open || !known {
		t.Fatal("LidOpen must be current before events are read")
	}
	for i := range flaps {
		ev := recv(t, w)
		if (ev.Kind == LidOpened) != (i%2 == 1) || ev.Initial != (i == 0) {
			t.Fatalf("event %d: %+v", i, ev)
		}
	}
}

func TestPowerSourceCoalesces(t *testing.T) {
	w := newWatcher(sessionHold)
	defer w.Stop()
	for i := range 1000 {
		w.setting(guidPowerSource, uint32(i%2))
	}
	w.setting(guidLidSwitch, 0)
	n := 0
	for recv(t, w).Kind == PowerSource {
		n++
	}
	// One may already be on its way out while the rest collapse behind it.
	if n < 1 || n > 2 {
		t.Fatalf("got %d power events", n)
	}
}

func TestSimulated(t *testing.T) {
	w, in := NewSimulated()
	if _, known := w.LidOpen(); known {
		t.Fatal("lid must start unknown")
	}
	in <- Event{Kind: LidClosed, Initial: true}
	in <- Event{Kind: UserBack}
	in <- Event{Kind: LidOpened}
	close(in)
	if ev := recv(t, w); ev != (Event{LidClosed, true}) {
		t.Fatalf("got %+v", ev)
	}
	want(t, recv(t, w), UserBack)
	want(t, recv(t, w), LidOpened)
	if open, known := w.LidOpen(); !open || !known {
		t.Fatal("LidOpen must follow simulated events")
	}
	if _, ok := <-w.Events(); ok {
		t.Fatal("events must close after the input does")
	}
	w.Ack()
	w.Stop()
	w.Stop()
}

func TestWindowMessages(t *testing.T) {
	last := fakeInput(t)
	w, open, known := startSettled(t, sessionHold)
	t.Logf("live: lid open=%v known=%v", open, known)
	if v, _, _ := procIsWindowVisible.Call(w.hwnd); v != 0 {
		t.Fatal("window must stay hidden")
	}

	sendSetting(w, guidLidSwitch, 1)
	sendSetting(w, guidLidSwitch, 0)
	recvKind(t, w, LidClosed)
	if open, _ := w.LidOpen(); open {
		t.Fatal("lid should read closed")
	}
	sendSetting(w, guidLidSwitch, 1)
	recvKind(t, w, LidOpened)
	sendSetting(w, guidConsoleScreen, screenOff)
	last.Store(tick() + 1000)
	sendSetting(w, guidConsoleScreen, screenOn)
	recvKind(t, w, UserBack)
	sendSetting(w, guidPowerSource, 2)
	recvKind(t, w, PowerSource)
	sendSetting(w, windows.GUID{Data1: 1}, 1)
	send(w, wmPowerBroadcast, pbtPowerSettingChange, 0)

	send(w, wmClose, 0, 0)
	send(w, wmPowerBroadcast, pbtSuspend, 0)
	send(w, wmPowerBroadcast, pbtSuspend, 0)
	want(t, recv(t, w), Suspending)
}

// A lid change missed during sleep is picked up on resume.
func TestResumeRefreshesLid(t *testing.T) {
	w, open, known := startSettled(t, sessionHold)
	if !known {
		t.Skip("no lid on this machine")
	}
	real := map[bool]Kind{true: LidOpened, false: LidClosed}
	fake := uint32(1)
	if open {
		fake = 0
	}
	sendSetting(w, guidLidSwitch, fake)
	recvKind(t, w, real[!open])
	send(w, wmPowerBroadcast, pbtSuspend, 0)
	recvKind(t, w, Suspending)
	send(w, wmPowerBroadcast, pbtResumeAutomatic, 0)
	send(w, wmPowerBroadcast, pbtResumeSuspend, 0)
	recvKind(t, w, Resumed)
	recvKind(t, w, real[open])
}

func TestSessionEndWaitsForAck(t *testing.T) {
	w, _, _ := startSettled(t, time.Minute)
	if send(w, wmQueryEndSession, 0, 0) != 1 {
		t.Fatal("must not block the shutdown")
	}
	send(w, wmEndSession, 0, 0) // cancelled: returns at once, no event
	w.Ack()                     // a stray Ack must not count for the real one

	returned := make(chan struct{})
	go func() {
		send(w, wmEndSession, 1, 0)
		close(returned)
	}()
	want(t, recvKind(t, w, SessionEnding), SessionEnding)
	select {
	case <-returned:
		t.Fatal("returned before Ack")
	case <-time.After(100 * time.Millisecond):
	}
	w.Ack()
	select {
	case <-returned:
	case <-time.After(3 * time.Second):
		t.Fatal("Ack did not release the session end")
	}
}

func TestSessionEndTimeoutAndStop(t *testing.T) {
	w, _, _ := startSettled(t, 50*time.Millisecond)
	send(w, wmEndSession, 1, 0) // nobody answers: must still return
	recvKind(t, w, SessionEnding)

	w, _, _ = startSettled(t, time.Minute)
	go send(w, wmEndSession, 1, 0)
	recvKind(t, w, SessionEnding)
	stopped := make(chan struct{})
	go func() { w.Stop(); close(stopped) }()
	select {
	case <-stopped:
	case <-time.After(3 * time.Second):
		t.Fatal("Stop must release a pending session end")
	}
}

func TestManyWatchers(t *testing.T) {
	var ws []*Watcher
	for range 8 {
		w, err := Start()
		if err != nil {
			t.Fatal(err)
		}
		ws = append(ws, w)
	}
	last := ws[len(ws)-1]
	sendSetting(last, guidLidSwitch, 1)
	sendSetting(last, guidLidSwitch, 0)
	recvKind(t, last, LidClosed)

	// Stop from several goroutines, with unread events, right after Start.
	for _, w := range ws {
		done := make(chan struct{}, 2)
		for range 2 {
			go func() { w.Stop(); done <- struct{}{} }()
		}
		for range 2 {
			select {
			case <-done:
			case <-time.After(3 * time.Second):
				t.Fatal("Stop timed out")
			}
		}
		if _, ok := <-w.Events(); ok {
			t.Fatal("events must be closed after Stop")
		}
	}
	watchersMu.RLock()
	defer watchersMu.RUnlock()
	if len(watchers) != 0 {
		t.Fatalf("%d watchers leaked", len(watchers))
	}
}

func TestIsExternal(t *testing.T) {
	const pci = `\\?\PCI#VEN_8086&DEV_46A8#3&11583659&0&10#{5b45201d-f2f2-4f3b-85bb-30ff1f953599}`
	cases := []struct {
		name    string
		tech    uint32
		adapter string
		want    bool
	}{
		{"internal", techInternal, pci, false},
		{"LVDS", techLVDS, pci, false},
		{"eDP", techDisplayPortEmbedded, pci, false},
		{"UDI embedded", techUDIEmbedded, pci, false},
		{"VGA", 0, pci, true},
		{"HDMI", 5, pci, true},
		{"DisplayPort", 10, pci, true},
		{"USB4 tunnel", 18, pci, true},
		{"other", 0xFFFFFFFF, pci, true},
		{"Miracast", techMiracast, `\\?\SWD#x`, true},
		{"DisplayLink", 16, `\\?\USB#VID_17E9&PID_6000#1`, true},
		{"virtual", techIndirectVirtual, pci, false},
		{"virtual claiming HDMI", 5, `\\?\Root#DISPLAY#0000#{x}`, false},
		{"adapter unknown", 5, "", true},
	}
	for _, c := range cases {
		if got := isExternal(c.tech, func() string { return c.adapter }); got != c.want {
			t.Errorf("%s: got %v", c.name, got)
		}
	}
}

func TestExternalDisplayLive(t *testing.T) {
	if s := unsafe.Sizeof(displayPath{}); s != 72 {
		t.Fatalf("DISPLAYCONFIG_PATH_INFO is %d bytes, want 72", s)
	}
	for _, p := range activePaths() {
		t.Logf("live path: technology=%#x available=%d adapter=%s", p.Technology, p.TargetAvailable, adapterPath(p.TargetAdapter))
	}
	t.Logf("live: ExternalDisplay=%v", ExternalDisplay())
}
