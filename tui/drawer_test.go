package tui

import (
	"strings"
	"testing"
)

func TestVitalsShowEverySection(t *testing.T) {
	out := text(press(open(t, newFake("coma"), 140, 50), "v"))
	for _, want := range []string{
		"SYSTEM & POWER VITALS", "11.4/16G", "-7.8W out", "89% hp", "3 nets",
		"PROTECTED WORKLOAD", "FROZEN BLOAT", "chrome.exe",
		"NETWORK / HOTSPOT", "Pixel_HS", "VISIBLE NETWORKS", "Campus-WiFi", "78%",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("vitals lack %q:\n%s", want, out)
		}
	}
}

// At 80x24 the list used to be pushed off-screen, so scrolling appeared to do nothing.
func TestVitalsScrollToTheEndAtEverySize(t *testing.T) {
	for _, size := range [][2]int{{40, 12}, {80, 24}, {100, 18}, {100, 30}, {140, 40}} {
		m := press(open(t, newFake("coma"), size[0], size[1]), "v")
		if !strings.Contains(text(m), "PROTECTED WORKLOAD") {
			t.Errorf("%v: list is not visible:\n%s", size, text(m))
		}
		for i := 0; i < 60; i++ {
			m = press(m, "j")
		}
		if !strings.Contains(text(m), "in coma     2h 14m") {
			t.Errorf("%v: cannot scroll to the last line:\n%s", size, text(m))
		}
	}
}

func TestLiveAndDryRunVitalsNeverMix(t *testing.T) {
	f := newFake("normal")
	m := open(t, f, 100, 40)
	m, live := m.Update(key("v"))
	m = animate(m)
	m, _ = m.Update(key("d")) // the live result is still on its way
	for _, msg := range run(live) {
		if v, ok := msg.(vitalsMsg); ok {
			next, cmd := m.Update(v)
			if strings.Contains(text(next), "PROTECTED WORKLOAD") {
				t.Fatalf("live vitals shown as a dry run:\n%s", text(next))
			}
			m = settle(next, cmd)
		}
	}
	if out := text(m); !strings.Contains(out, "DRY-RUN") {
		t.Fatalf("dry run never arrived:\n%s", out)
	}
	if m = press(m, "v"); strings.Contains(text(m), "DRY-RUN") || !strings.Contains(text(m), "WOULD FREEZE BLOAT") {
		t.Fatalf("v must switch to live vitals:\n%s", text(m))
	}
}

func TestVitalsClaimOnlyWhatIsTrue(t *testing.T) {
	coma := text(press(open(t, newFake("coma"), 140, 50), "v"))
	normal := text(press(open(t, newFake("normal"), 140, 50), "v"))
	if !strings.Contains(coma, "FROZEN BLOAT") || strings.Contains(coma, "WOULD FREEZE") {
		t.Errorf("Coma:\n%s", coma)
	}
	if strings.Contains(normal, "FROZEN") || strings.Contains(normal, "in coma") || !strings.Contains(normal, "WOULD FREEZE") {
		t.Errorf("awake:\n%s", normal)
	}
	if strings.Contains(coma+normal, "Zombie") {
		t.Error("nobody counts Zombies")
	}
}
