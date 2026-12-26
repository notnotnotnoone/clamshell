package reaper

import (
	"os/exec"
	"testing"
	"time"

	"clamshell/core/freeze"
	"clamshell/core/proc"
)

const limit = 3 * time.Minute

var t0 = time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)

func browser(pid, ppid int, args string) Candidate {
	return Candidate{Info: proc.Info{PID: pid, PPID: ppid, Name: "chrome.exe", Created: uint64(pid), CmdLine: "chrome.exe " + args},
		IsChild: true}
}

// run ticks every 30 seconds with whatever at returns and reports the root PIDs reaped at the end.
func run(r *Reaper, start time.Time, total time.Duration, at func(d time.Duration) []Candidate) (last []Candidate) {
	for d := time.Duration(0); d <= total; d += 30 * time.Second {
		last = r.Tick(start.Add(d), at(d), limit)
	}
	return last
}

func fixed(c ...Candidate) func(time.Duration) []Candidate {
	return func(time.Duration) []Candidate { return c }
}

func TestReapsOnlyIdleOrphanedAutomationBrowsers(t *testing.T) {
	with := func(c Candidate, f func(*Candidate)) Candidate { f(&c); return c }
	cases := []struct {
		name string
		c    Candidate
		want bool
	}{
		{"orphaned headless", browser(1000, 900, "--headless=new"), true},
		{"orphaned headless outside our agents", with(browser(1000, 900, "--headless"), func(c *Candidate) { c.IsChild = false }), true},
		{"orphaned pipe", browser(1000, 900, "--remote-debugging-pipe"), true},
		{"orphaned random port", browser(1000, 900, "--remote-debugging-port=0"), true},
		{"orphaned headless with a random port", browser(1000, 900, "--headless --remote-debugging-port=0"), true},
		{"shared on a fixed port", browser(1000, 900, "--headless --remote-debugging-port=9222"), false},
		{"driver of a thinking agent is alive", with(browser(1000, 900, "--headless"), func(c *Candidate) { c.ParentAlive = true }), false},
		{"pipe with a live driver", with(browser(1000, 900, "--remote-debugging-pipe"), func(c *Candidate) { c.ParentAlive = true }), false},
		{"user's browser", browser(1000, 900, "--profile-directory=Default"), false},
		{"browser child process", browser(1000, 900, "--type=renderer --headless"), false},
		{"node", with(browser(1000, 900, "--headless"), func(c *Candidate) { c.Name = "node.exe" }), false},
		{"self", with(browser(1000, 900, "--headless"), func(c *Candidate) { c.IsSelf = true }), false},
		{"ancestor", with(browser(1000, 900, "--headless"), func(c *Candidate) { c.IsAncestor = true }), false},
		{"no identity", with(browser(1000, 900, "--headless"), func(c *Candidate) { c.Created = 0 }), false},
	}
	for _, c := range cases {
		if got := run(New(), t0, limit-30*time.Second, fixed(c.c)); len(got) != 0 {
			t.Errorf("%s: reaped before the threshold", c.name)
		}
		got := run(New(), t0, limit, fixed(c.c))
		if (len(got) == 1) != c.want {
			t.Errorf("%s: want reaped=%v, got %v", c.name, c.want, got)
		}
	}
}

func TestActivityAnywhereInTheTreeKeepsItAlive(t *testing.T) {
	root := browser(1000, 900, "--headless")
	kid := browser(1001, 1000, "--type=renderer")
	grown := func(perTick time.Duration) func(time.Duration) []Candidate {
		return func(d time.Duration) []Candidate {
			k := kid
			k.CPU = time.Duration(d/(30*time.Second)) * perTick
			return []Candidate{root, k}
		}
	}
	if got := run(New(), t0, 2*limit, grown(500*time.Millisecond)); len(got) != 0 {
		t.Errorf("a working renderer must keep the browser: %v", got)
	}
	got := run(New(), t0, limit, grown(20*time.Millisecond))
	if len(got) != 1 || got[0].PID != 1000 {
		t.Errorf("idle timers must not keep it, and only the root is returned: %v", got)
	}
	churn := func(d time.Duration) []Candidate {
		return []Candidate{root, browser(1001+int(d/(30*time.Second)), 1000, "--type=renderer")}
	}
	if got := run(New(), t0, 2*limit, churn); len(got) != 0 {
		t.Errorf("opening pages is activity: %v", got)
	}
	agent := Candidate{Info: proc.Info{PID: 1002, PPID: 1000, Name: "claude.exe", Created: 1002}}
	if got := run(New(), t0, 2*limit, fixed(root, agent)); len(got) != 0 {
		t.Errorf("a tree holding an agent must never be reaped: %v", got)
	}
}

func TestSleepClockJumpAndPIDReuseRestartTheTimer(t *testing.T) {
	c := browser(1000, 900, "--headless")
	for _, jump := range []time.Duration{8 * time.Hour, -time.Hour} {
		r := New()
		run(r, t0, limit-30*time.Second, fixed(c))
		if got := r.Tick(t0.Add(jump), fixed(c)(0), limit); len(got) != 0 {
			t.Errorf("jump %v counted as idle time", jump)
		}
		if got := run(r, t0.Add(jump), limit, fixed(c)); len(got) != 1 {
			t.Errorf("jump %v: should be reaped after a full threshold awake", jump)
		}
	}
	r := New()
	run(r, t0, limit-30*time.Second, fixed(c))
	reused := c
	reused.Created++
	if got := r.Tick(t0.Add(limit), fixed(reused)(0), limit); len(got) != 0 {
		t.Error("a new process with an old PID starts from zero")
	}
}

func TestCandidates(t *testing.T) {
	got := map[int]Candidate{}
	for _, c := range Candidates([]proc.Info{
		{PID: 10, Name: "explorer.exe", Created: 1},
		{PID: 20, PPID: 10, Name: "wt.exe", Created: 2},
		{PID: 30, PPID: 20, Name: "coma.exe", Created: 3},
		{PID: 40, PPID: 10, Name: "claude.exe", Created: 4},
		{PID: 50, PPID: 40, Name: "chrome.exe", Created: 5},
		{PID: 60, PPID: 50, Name: "chrome.exe", Created: 2}, // older than PID 50, so its parent is gone
	}, 30) {
		got[c.PID] = c
	}
	if !got[30].IsSelf || !got[20].IsAncestor || got[30].IsAncestor {
		t.Errorf("self or ancestor wrong: %+v", got)
	}
	if !got[50].IsChild || !got[50].ParentAlive || got[60].IsChild || got[60].ParentAlive {
		t.Errorf("child or parent wrong: %+v %+v", got[50], got[60])
	}
}

func TestKillTreeLabRat(t *testing.T) {
	// cmd starts ping as its child, so both must die.
	cmd := exec.Command("cmd.exe", "/c", "ping -n 60 127.0.0.1 & rem")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { _ = cmd.Wait(); close(done) }()
	defer func() { _ = cmd.Process.Kill() }()

	var id, child freeze.ProcID
	for deadline := time.Now().Add(5 * time.Second); child.PID == 0; time.Sleep(50 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("lab rat never started its child")
		}
		procs, err := proc.List()
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range procs {
			if p.PID == cmd.Process.Pid {
				id = p.ID()
			}
			if p.PPID == cmd.Process.Pid && freeze.NormName(p.Name) == "ping" {
				child = p.ID()
			}
		}
	}

	wrong := id
	wrong.Created++
	if err := KillTree(wrong); err != nil || !freeze.Alive(id) {
		t.Fatalf("a stale identity must kill nothing and report nothing: %v", err)
	}
	if err := KillTree(id); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("root survived")
	}
	for deadline := time.Now().Add(5 * time.Second); freeze.Alive(child); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("child survived")
		}
	}
	if err := KillTree(id); err != nil {
		t.Fatalf("killing a dead tree should be a no-op: %v", err)
	}
	for _, bad := range []freeze.ProcID{{PID: 4, Created: 1}, {PID: id.PID}} {
		if KillTree(bad) == nil {
			t.Errorf("must refuse %+v", bad)
		}
	}
}
