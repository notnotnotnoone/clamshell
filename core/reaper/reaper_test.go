package reaper

import (
	"testing"
	"time"
)

func TestReaperNormalAndDeepThresholds(t *testing.T) {
	r := New()
	t0 := time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)

	candidates := []Candidate{
		{PID: 1001, Name: "chrome.exe", IsChild: true},
		{PID: 1002, Name: "node.exe", IsChild: true},
		{PID: 1003, Name: "vite.exe", IsChild: true},
		{PID: 1004, Name: "next", IsChild: true},
		{PID: 1005, Name: "msedge.exe", IsChild: true},
		{PID: 1006, Name: "chromium.exe", IsChild: true},
	}

	// First tick at t0: none >= 180s.
	if got := r.Tick(t0, candidates, 180*time.Second); len(got) != 0 {
		t.Fatalf("t0: expected 0 zombies, got %v", got)
	}

	// At +59s under deep coma threshold (60s): still 0.
	if got := r.Tick(t0.Add(59*time.Second), candidates, 60*time.Second); len(got) != 0 {
		t.Fatalf("t0+59s: expected 0 zombies, got %v", got)
	}

	// At +60s under deep coma threshold (60s): all 6 selected.
	if got := r.Tick(t0.Add(60*time.Second), candidates, 60*time.Second); len(got) != len(candidates) {
		t.Fatalf("t0+60s deep: expected %d zombies, got %d", len(candidates), len(got))
	}

	// At +179s under normal threshold (180s): still 0.
	if got := r.Tick(t0.Add(179*time.Second), candidates, 180*time.Second); len(got) != 0 {
		t.Fatalf("t0+179s normal: expected 0 zombies, got %v", got)
	}

	// At +180s under normal threshold (180s): all 6 selected.
	if got := r.Tick(t0.Add(180*time.Second), candidates, 180*time.Second); len(got) != len(candidates) {
		t.Fatalf("t0+180s normal: expected %d zombies, got %d", len(candidates), len(got))
	}
}

func TestReaperPrunesExitedPIDs(t *testing.T) {
	r := New()
	t0 := time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)

	c1 := Candidate{PID: 2001, Name: "chrome.exe", IsChild: true}
	c2 := Candidate{PID: 2002, Name: "node.exe", IsChild: true}

	if got := r.Tick(t0, []Candidate{c1, c2}, 60*time.Second); len(got) != 0 {
		t.Fatalf("t0: expected 0, got %v", got)
	}

	// At t0+30s, c1 exited so only c2 is present -> c1 must be pruned.
	if got := r.Tick(t0.Add(30*time.Second), []Candidate{c2}, 60*time.Second); len(got) != 0 {
		t.Fatalf("t0+30s: expected 0, got %v", got)
	}

	// At t0+60s, PID 2001 reappears (e.g. PID reuse): its timer must have reset to t0+60s!
	got := r.Tick(t0.Add(60*time.Second), []Candidate{c1, c2}, 60*time.Second)
	if len(got) != 1 || got[0].PID != 2002 {
		t.Fatalf("t0+60s: expected only PID 2002, got %v", got)
	}

	// At t0+119s, c1 has only been alive 59s since reappearing.
	got = r.Tick(t0.Add(119*time.Second), []Candidate{c1}, 60*time.Second)
	if len(got) != 0 {
		t.Fatalf("t0+119s: expected 0 (c1 only 59s since reappear), got %v", got)
	}

	// At t0+120s, c1 reaches 60s.
	got = r.Tick(t0.Add(120*time.Second), []Candidate{c1}, 60*time.Second)
	if len(got) != 1 || got[0].PID != 2001 {
		t.Fatalf("t0+120s: expected PID 2001, got %v", got)
	}
}

func TestReaperNeverSelectsNonCandidatesOrProtected(t *testing.T) {
	r := &Reaper{} // also verify zero-value initialization
	t0 := time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)

	candidates := []Candidate{
		{PID: 4, Name: "chrome.exe", IsChild: true},                    // system PID <= 4
		{PID: 3001, Name: "chrome.exe", IsSelf: true, IsChild: true},   // IsSelf
		{PID: 3002, Name: "node.exe", IsAncestor: true, IsChild: true}, // IsAncestor
		{PID: 3003, Name: "chrome.exe", IsChild: false},                // not IsChild
		{PID: 3004, Name: "pwsh.exe", IsChild: true},                   // non-reapable shell
		{PID: 3005, Name: "claude.exe", IsChild: true},                 // agentName
		{PID: 3006, Name: "antigravity.exe", IsChild: true},            // agentName
		{PID: 3007, Name: "openclaw.exe", IsChild: true},               // agentName
		{PID: 3008, Name: "T3 Code.exe", IsChild: true},                // agentName
		{PID: 3009, Name: "coma.exe", IsChild: true},                   // agentName
		{PID: 3010, Name: "discord.exe", IsChild: true},                // unrelated app
	}

	_ = r.Tick(t0, candidates, 60*time.Second)
	got := r.Tick(t0.Add(300*time.Second), candidates, 60*time.Second)
	if len(got) != 0 {
		t.Fatalf("expected 0 protected/non-candidate PIDs, got %v", got)
	}
}
