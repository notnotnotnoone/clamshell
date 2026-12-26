package freeze

import (
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
)

func TestIdentifyAndAlive(t *testing.T) {
	r := startRat(t)
	if r.id.Created == 0 || !strings.HasSuffix(strings.ToLower(r.id.Name), ".exe") {
		t.Fatalf("incomplete identity: %+v", r.id)
	}
	if p, ok := find(r.id.PID); !ok || p.created != r.id.Created || p.ppid != os.Getpid() || p.name != r.id.Name {
		t.Fatalf("snapshot %+v disagrees with %+v", p, r.id)
	}
	reused := ProcID{PID: r.id.PID, Created: r.id.Created + 1}
	legacy := ProcID{PID: r.id.PID}
	if !Alive(r.id) || !Alive(legacy) || Alive(reused) {
		t.Fatalf("alive=%v legacy=%v reused=%v, want true true false", Alive(r.id), Alive(legacy), Alive(reused))
	}

	// cmd still holds a handle here, so the dead process can be opened.
	_ = r.cmd.Process.Kill()
	_, _ = r.cmd.Process.Wait()
	if Alive(r.id) || Alive(legacy) {
		t.Fatal("a dead process counts as alive")
	}
	if _, err := Identify(r.id.PID); !errors.Is(err, ErrGone) {
		t.Fatalf("Identify of a dead process: %v", err)
	}
}

func TestBadPIDs(t *testing.T) {
	for _, pid := range []int{-1, 0, os.Getpid() + 1} {
		if Alive(ProcID{PID: pid}) {
			t.Errorf("PID %d is alive", pid)
		}
		if _, err := Identify(pid); err == nil {
			t.Errorf("Identify(%d) worked", pid)
		}
	}
}

func TestAccessDenied(t *testing.T) {
	r := startRat(t, denyAll(t))
	if r.id.Created == 0 || r.id.Name == "" {
		t.Fatalf("incomplete identity: %+v", r.id)
	}
	reused := ProcID{PID: r.id.PID, Created: r.id.Created + 1}
	if !Alive(r.id) || Alive(reused) {
		t.Fatal("identity must work without a handle")
	}
	if err := Suspend(r.id); err == nil || errors.Is(err, ErrGone) {
		t.Fatalf("Suspend: %v", err)
	}
	if _, err := Capture(r.id); err == nil {
		t.Fatal("Capture worked")
	}
	th := Throttled{ProcID: r.id}
	if ApplyThrottle(th) == nil || Unthrottle(th) == nil || Resume(r.id) == nil {
		t.Fatal("denied calls must report an error so the undo record is kept")
	}
	if err := Resume(reused); err != nil {
		t.Fatalf("Resume of a reused PID: %v", err)
	}
	r.mustRun("denied rat")
}

func TestRefusesUnsafeTargets(t *testing.T) {
	self, err := Identify(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	r := startRat(t)
	for _, id := range []ProcID{self, {PID: 4, Created: 1}, {PID: r.id.PID}} {
		if Suspend(id) == nil || ApplyThrottle(Throttled{ProcID: id}) == nil {
			t.Errorf("touched %+v", id)
		}
	}
	r.mustRun("legacy id")
}

func TestDescendantsGuardAgainstPIDReuse(t *testing.T) {
	procs := []procInfo{
		{pid: 10, ppid: 1, created: 100},
		{pid: 20, ppid: 10, created: 110},
		{pid: 30, ppid: 20, created: 120},
		{pid: 40, ppid: 10, created: 90},  // older than its "parent"
		{pid: 50, ppid: 60, created: 130}, // 60 is gone
		{pid: 70, ppid: 80, created: 140},
		{pid: 80, ppid: 1, created: 150}, // took over PID 80
		{pid: 90, ppid: 80, created: 160},
		{pid: 0, ppid: 0},
	}
	cases := []struct {
		name string
		root ProcID
		want []int
	}{
		{"alive", ProcID{PID: 10, Created: 100}, []int{20, 30}},
		{"gone", ProcID{PID: 60, Created: 100}, []int{50}},
		{"gone and reused", ProcID{PID: 80, Created: 100}, []int{70}},
		{"none", ProcID{PID: 99, Created: 100}, nil},
	}
	for _, c := range cases {
		var got []int
		for _, p := range descendants(procs, c.root) {
			got = append(got, p.pid)
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("%s: got %v want %v", c.name, got, c.want)
		}
	}
}
