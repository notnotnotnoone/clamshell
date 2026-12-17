package lid

import (
	"encoding/binary"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

func buildSettingPayload(g windows.GUID, dataLen uint32, val uint32) []byte {
	buf := make([]byte, 24)
	binary.LittleEndian.PutUint32(buf[0:4], g.Data1)
	binary.LittleEndian.PutUint16(buf[4:6], g.Data2)
	binary.LittleEndian.PutUint16(buf[6:8], g.Data3)
	copy(buf[8:16], g.Data4[:])
	binary.LittleEndian.PutUint32(buf[16:20], dataLen)
	binary.LittleEndian.PutUint32(buf[20:24], val)
	return buf
}

func TestParsePowerSetting(t *testing.T) {
	open, ok := ParsePowerSetting(buildSettingPayload(guidLidswitchStateChange, 4, 0))
	if !ok || open {
		t.Fatalf("closed lid: want (false, true), got (%v, %v)", open, ok)
	}

	open, ok = ParsePowerSetting(buildSettingPayload(guidLidswitchStateChange, 4, 1))
	if !ok || !open {
		t.Fatalf("open lid: want (true, true), got (%v, %v)", open, ok)
	}

	// Non-lid GUID should be ignored.
	otherGUID := windows.GUID{Data1: 0x11111111}
	if open, ok := ParsePowerSetting(buildSettingPayload(otherGUID, 4, 1)); ok || open {
		t.Fatalf("other GUID: want (false, false), got (%v, %v)", open, ok)
	}

	// Short buffer.
	if _, ok := ParsePowerSetting([]byte{1, 2, 3}); ok {
		t.Fatal("expected false for short buffer")
	}

	// DataLength < 4.
	if _, ok := ParsePowerSetting(buildSettingPayload(guidLidswitchStateChange, 2, 1)); ok {
		t.Fatal("expected false for dataLen < 4")
	}

	// DataLength exceeds actual slice length.
	if _, ok := ParsePowerSetting(buildSettingPayload(guidLidswitchStateChange, 16, 1)); ok {
		t.Fatal("expected false when dataLen exceeds buffer")
	}
}

func TestNewSimulated(t *testing.T) {
	w, ch := NewSimulated()
	defer w.Stop()

	ch <- Event{Open: false}
	ch <- Event{Open: true}

	ev1 := <-w.Events()
	if ev1.Open {
		t.Fatal("expected closed event first")
	}
	ev2 := <-w.Events()
	if !ev2.Open {
		t.Fatal("expected open event second")
	}

	// Idempotent Stop.
	w.Stop()
	w.Stop()
}

func TestHandleStateFiltersInitialAndDuplicates(t *testing.T) {
	// Starting with lid open: initial open broadcast must not emit.
	w := &Watcher{}
	if w.handleState(true) {
		t.Fatal("initial open broadcast must be suppressed")
	}
	if w.handleState(true) {
		t.Fatal("duplicate open broadcast must be suppressed")
	}
	if !w.handleState(false) {
		t.Fatal("open -> closed transition should emit")
	}
	if w.handleState(false) {
		t.Fatal("duplicate closed broadcast must be suppressed")
	}
	if !w.handleState(true) {
		t.Fatal("closed -> open transition should emit")
	}

	// Starting with lid already closed: initial closed broadcast must not emit,
	// and subsequent open must emit.
	w2 := &Watcher{}
	if w2.handleState(false) {
		t.Fatal("initial closed broadcast must be suppressed")
	}
	if !w2.handleState(true) {
		t.Fatal("closed -> open transition from initial closed should emit")
	}
}

func TestStartStopLifecycle(t *testing.T) {
	w, err := Start()
	if err != nil {
		t.Fatalf("Start() failed: %v", err)
	}

	// Ensure Windows' initial RegisterPowerSettingNotification broadcast does
	// not leak as a spurious lid-open event.
	select {
	case ev := <-w.Events():
		t.Fatalf("unexpected initial lid event after Start(): %+v", ev)
	case <-time.After(100 * time.Millisecond):
	}

	done := make(chan struct{})
	go func() {
		w.Stop()
		w.Stop() // verify idempotent Stop
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("Watcher.Stop() timed out")
	}
}

// The screen can time out and Modern Standby can start with the lid still open.
// No lid transition happens then, so waking the screen has to count as "open".
func TestDisplayWakeWithLidNeverClosed(t *testing.T) {
	w := &Watcher{}
	w.handleState(true)
	if w.handleDisplay(displayOn) {
		t.Fatal("initial display-on broadcast must not emit")
	}
	if w.handleDisplay(displayOff) {
		t.Fatal("display off must not emit")
	}
	if !w.handleDisplay(displayOn) {
		t.Fatal("display off -> on with lid never closed should emit")
	}
}

func TestDisplayWakeIgnoredOnceLidWasClosed(t *testing.T) {
	// Lid-shut session: the screen may blink on, but only the lid thaws.
	w := &Watcher{}
	w.handleState(true)
	w.handleState(false)
	w.handleDisplay(displayOff)
	if w.handleDisplay(displayOn) {
		t.Fatal("display wake with lid closed must not emit")
	}

	// Unknown lid state: stay frozen.
	w2 := &Watcher{}
	w2.handleDisplay(displayOff)
	if w2.handleDisplay(displayOn) {
		t.Fatal("display wake with unknown lid state must not emit")
	}
}
