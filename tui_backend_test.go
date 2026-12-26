package main

import (
	"fmt"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"clamshell/core/autostart"
	"clamshell/core/power"
	"clamshell/tui"
)

type tuiPrompt = tui.PromptItem

// pretendAuto runs Status against a temp folder, a private host lock and a pretend login entry.
func pretendAuto(t *testing.T) (enabled *atomic.Bool) {
	t.Helper()
	t.Setenv("COMA_HOME", t.TempDir())
	autostart.UseNamespace(fmt.Sprintf("tui-%d-%d", os.Getpid(), time.Now().UnixNano()))
	enabled = new(atomic.Bool)
	oldEnabled, oldTidied, oldAwait := autoEnabled, tidied, awaitTidy
	autoEnabled, tidied, awaitTidy = enabled.Load, make(chan struct{}), sync.OnceFunc(waitTidied)
	t.Cleanup(func() { autoEnabled, tidied, awaitTidy = oldEnabled, oldTidied, oldAwait })
	return enabled
}

func TestAutoNeedsALivingHelper(t *testing.T) {
	enabled := pretendAuto(t)
	close(tidied)
	enabled.Store(true)
	var b prodTUIBackend
	if b.Status().Auto || b.AutoEnabled() {
		t.Fatal("Auto shows as on although the helper is dead")
	}
	release, ok, err := autostart.AcquireHost()
	if err != nil || !ok {
		t.Fatal(ok, err)
	}
	defer release()
	st := b.Status()
	if !st.Auto || !b.AutoEnabled() {
		t.Fatal("Auto shows as off although the helper runs")
	}
	if want := loadConfig().BatteryCritical; st.BatteryCritical != want {
		t.Fatalf("critical battery %d, want %d", st.BatteryCritical, want)
	}
	enabled.Store(false)
	if b.Status().Auto {
		t.Fatal("Auto shows as on without its login entry")
	}
}

func TestFirstStatusWaitsForTheRepair(t *testing.T) {
	enabled := pretendAuto(t)
	release, _, err := autostart.AcquireHost()
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	got := make(chan tui.StatusSnapshot, 1)
	go func() { got <- prodTUIBackend{}.Status() }()
	time.Sleep(1500 * time.Millisecond)
	enabled.Store(true)
	close(tidied)
	if st := <-got; !st.Auto {
		t.Fatal("the first status did not wait")
	}
}

func TestRepairCannotBlockTheAppForever(t *testing.T) {
	pretendAuto(t)
	start := time.Now()
	awaitTidy()
	awaitTidy() // only the first one waits
	if d := time.Since(start); d < 2*time.Second || d > 4*time.Second {
		t.Fatalf("waited %v", d)
	}
}

func TestActivePlanName(t *testing.T) {
	plans := []power.Plan{{Name: "Balanced"}, {Name: "My plan", Active: true}}
	if got := activePlanName(plans); got != "My plan" {
		t.Fatalf("got %q", got)
	}
	if got := activePlanName(nil); got != "" {
		t.Fatalf("got %q", got)
	}
}
