package tui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

func TestDrawerRendersAllSections(t *testing.T) {
	d := NewDrawer()
	d.SetSize(44, 30)
	v := NewDemoBackend("coma").InspectVitals(false)
	d.SetVitals(v, false)
	out := d.View(ThemeForMode("coma"))

	for _, want := range []string{
		"PROTECTED WORKLOAD",
		"FROZEN BLOAT",
		"NETWORK / HOTSPOT",
		"POWER",
		"chrome.exe",
		"Pixel_HS",
		"Zombie",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("expected drawer to contain %q, got:\n%s", want, out)
		}
	}
}

func TestComposeHeroAndDrawerSplitVsVertical(t *testing.T) {
	hero := "HERO_LINE_1\nHERO_LINE_2"
	drawer := "DRAWER_LINE_1\nDRAWER_LINE_2"

	closed := ComposeHeroAndDrawer(hero, drawer, 0.0, 120, 35)
	if strings.Contains(closed, "DRAWER_LINE_1") {
		t.Fatalf("closed compose should not show drawer")
	}

	wide := ComposeHeroAndDrawer(hero, drawer, 1.0, 120, 35)
	// Side-by-side: HERO_LINE_1 and DRAWER_LINE_1 appear on the same line.
	foundSameLine := false
	for _, line := range strings.Split(wide, "\n") {
		if strings.Contains(line, "HERO_LINE_1") && strings.Contains(line, "DRAWER_LINE_1") {
			foundSameLine = true
			break
		}
	}
	if !foundSameLine {
		t.Fatalf("expected side-by-side Split Reveal at width 120, got:\n%s", wide)
	}

	narrow := ComposeHeroAndDrawer(hero, drawer, 1.0, 80, 30)
	// Stacked vertically: HERO_LINE_1 and DRAWER_LINE_1 on different lines.
	for _, line := range strings.Split(narrow, "\n") {
		if strings.Contains(line, "HERO_LINE_1") && strings.Contains(line, "DRAWER_LINE_1") {
			t.Fatalf("expected vertical stack at width 80, got side-by-side")
		}
	}
	if !strings.Contains(narrow, "DRAWER_LINE_1") {
		t.Fatalf("expected drawer visible at width 80")
	}
}

func TestDrawerScrollsDownToLowerSections(t *testing.T) {
	d := NewDrawer()
	d.SetSize(44, 18)
	v := NewDemoBackend("coma").InspectVitals(false)
	d.SetVitals(v, false)

	initial := d.View(ThemeForMode("coma"))
	if strings.Contains(initial, "POWER") {
		t.Fatalf("expected POWER to be below initial 14-line viewport, got:\n%s", initial)
	}

	for i := 0; i < 12; i++ {
		d, _ = d.Update(tea.KeyMsg{Type: tea.KeyDown})
	}
	if d.vp.YOffset == 0 {
		t.Fatalf("expected YOffset to advance after KeyDown, stayed at 0")
	}

	scrolled := d.View(ThemeForMode("deep-coma"))
	for _, want := range []string{"Pixel_HS", "POWER"} {
		if !strings.Contains(scrolled, want) {
			t.Errorf("expected scrolled drawer to contain %q, got:\n%s", want, scrolled)
		}
	}
}
