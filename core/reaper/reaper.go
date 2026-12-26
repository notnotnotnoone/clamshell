// Package reaper ends headless browsers that automation tools left behind.
package reaper

import (
	"errors"
	"fmt"
	"os"
	"time"

	"golang.org/x/sys/windows"

	"clamshell/core/freeze"
	"clamshell/core/proc"
)

// Candidate is one process of a snapshot. Tick needs the whole snapshot, not only
// browsers, because it adds up the CPU time of each browser's tree.
type Candidate struct {
	proc.Info
	IsSelf      bool
	IsAncestor  bool
	IsChild     bool // descends from an agent or from the shell that runs coma
	ParentAlive bool
}

// Candidates annotates a process snapshot for Tick.
func Candidates(procs []proc.Info, selfPID int) []Candidate {
	ancestors, roots := proc.ProtectedRoots(procs, selfPID)
	kids := proc.ChildrenFrom(procs, roots)
	byPID := make(map[int]proc.Info, len(procs))
	for _, p := range procs {
		byPID[p.PID] = p
	}
	out := make([]Candidate, len(procs))
	for i, p := range procs {
		parent, ok := byPID[p.PPID]
		out[i] = Candidate{
			Info:        p,
			IsSelf:      p.PID == selfPID,
			IsAncestor:  ancestors[p.PID] && p.PID != selfPID,
			IsChild:     kids[p.PID],
			ParentAlive: ok && p.StartedBy(parent),
		}
	}
	return out
}

// maxGap is the longest pause between ticks that still counts as idle time. A longer one
// means the laptop slept or the clock jumped, which says nothing about the browser.
const maxGap = 2 * time.Minute

type watch struct {
	since time.Time
	cpu   map[freeze.ProcID]time.Duration // CPU time of each tree member at since
}

// Reaper remembers how long each automation browser has been idle.
type Reaper struct {
	last    time.Time
	watched map[freeze.ProcID]*watch
}

func New() *Reaper { return &Reaper{} }

// Tick returns the root process of every orphaned automation browser whose whole tree did
// practically nothing for the full threshold.
func (r *Reaper) Tick(now time.Time, c []Candidate, threshold time.Duration) []Candidate {
	if gap := now.Sub(r.last); r.watched == nil || gap < 0 || gap > maxGap {
		r.watched = map[freeze.ProcID]*watch{}
	}
	r.last = now

	children := make(map[int][]Candidate, len(c))
	for _, p := range c {
		children[p.PPID] = append(children[p.PPID], p)
	}
	present := map[freeze.ProcID]bool{}
	var idle []Candidate
	for _, p := range c {
		if !reapable(p) {
			continue
		}
		cpu, ok := treeCPU(p, children)
		if !ok {
			continue
		}
		id := key(p.Info)
		if present[id] {
			continue
		}
		present[id] = true
		w := r.watched[id]
		if w == nil || busy(w.cpu, cpu, threshold) {
			r.watched[id] = &watch{since: now, cpu: cpu}
			continue
		}
		if now.Sub(w.since) >= threshold {
			idle = append(idle, p)
		}
	}
	for id := range r.watched {
		if !present[id] {
			delete(r.watched, id)
		}
	}
	return idle
}

// reapable: started by automation and abandoned by whoever started it. While its driver lives,
// the agent may just be thinking, and on a fixed debugging port anyone may still be using it.
func reapable(p Candidate) bool {
	return p.PID > 4 && p.Created != 0 && !p.IsSelf && !p.IsAncestor &&
		!p.ParentAlive && proc.IsAutomationBrowser(p.Info) && !proc.HasSharedDebugPort(p.Info)
}

func key(p proc.Info) freeze.ProcID { return freeze.ProcID{PID: p.PID, Created: p.Created} }

// treeCPU returns the CPU time of root and everything below it. ok is false when an agent
// or coma itself runs in there, so the tree must be left alone.
func treeCPU(root Candidate, children map[int][]Candidate) (cpu map[freeze.ProcID]time.Duration, ok bool) {
	cpu = map[freeze.ProcID]time.Duration{key(root.Info): root.CPU}
	for queue := []Candidate{root}; len(queue) > 0; queue = queue[1:] {
		for _, k := range children[queue[0].PID] {
			id := key(k.Info)
			if _, seen := cpu[id]; seen || !k.StartedBy(queue[0].Info) {
				continue
			}
			if k.IsSelf || k.IsAncestor || freeze.IsAgent(k.Name) {
				return nil, false
			}
			cpu[id] = k.CPU
			queue = append(queue, k)
		}
	}
	return cpu, true
}

// busy allows 0.5% of one core, enough for an idle browser's timers. A process that came
// or went means pages are opening and closing.
func busy(before, now map[freeze.ProcID]time.Duration, threshold time.Duration) bool {
	if len(before) != len(now) {
		return true
	}
	var used time.Duration
	for id, cpu := range now {
		was, ok := before[id]
		if !ok {
			return true
		}
		used += cpu - was
	}
	return used > max(threshold/200, 250*time.Millisecond)
}

// KillTree ends exactly the process id names and everything below it. A process that is
// already gone, or whose PID was reused, is not an error and nothing is killed.
func KillTree(id freeze.ProcID) error {
	if id.PID <= 4 || id.PID == os.Getpid() || id.Created == 0 {
		return fmt.Errorf("refusing to kill PID %d without a safe identity", id.PID)
	}
	root, err := openExact(id)
	if err != nil || root == 0 {
		return err
	}
	// Open handles keep the PIDs from being reused, so parent links stay valid until the end.
	handles := map[int]windows.Handle{id.PID: root}
	defer func() {
		for _, h := range handles {
			if h != 0 {
				_ = windows.CloseHandle(h)
			}
		}
	}()

	procs, err := proc.List()
	if err != nil {
		return err
	}
	if proc.AncestorsFrom(procs, os.Getpid())[id.PID] {
		return fmt.Errorf("refusing to kill PID %d: it is running coma", id.PID)
	}
	var errs []error
	kill := func(h windows.Handle, pid int) {
		// Access denied is also what an already exiting process answers.
		if err := windows.TerminateProcess(h, 1); err != nil && !exited(h) {
			errs = append(errs, fmt.Errorf("kill PID %d: %w", pid, err))
		}
	}
	// The root goes first so it cannot restart its children. Later passes catch
	// processes that were being started meanwhile.
	kill(root, id.PID)
	for range 3 {
		found := false
		for _, p := range below(procs, id) {
			if _, done := handles[p.PID]; done {
				continue
			}
			h, err := openExact(p.ID())
			if err != nil {
				errs = append(errs, err)
			}
			handles[p.PID] = h
			if h != 0 {
				found = true
				kill(h, p.PID)
			}
		}
		if !found {
			break
		}
		if procs, err = proc.List(); err != nil {
			return errors.Join(append(errs, err)...)
		}
	}
	return errors.Join(errs...)
}

func below(procs []proc.Info, root freeze.ProcID) []proc.Info {
	children := make(map[int][]proc.Info, len(procs))
	for _, p := range procs {
		children[p.PPID] = append(children[p.PPID], p)
	}
	var out []proc.Info
	seen := map[int]bool{root.PID: true}
	for queue := []proc.Info{{PID: root.PID, Created: root.Created}}; len(queue) > 0; queue = queue[1:] {
		for _, k := range children[queue[0].PID] {
			if !seen[k.PID] && k.StartedBy(queue[0]) {
				seen[k.PID] = true
				out = append(out, k)
				queue = append(queue, k)
			}
		}
	}
	return out
}

// openExact returns 0 without an error when that process instance no longer exists.
func openExact(id freeze.ProcID) (windows.Handle, error) {
	const access = windows.PROCESS_TERMINATE | windows.PROCESS_QUERY_LIMITED_INFORMATION | windows.SYNCHRONIZE
	h, err := windows.OpenProcess(access, false, uint32(id.PID))
	if err == windows.ERROR_INVALID_PARAMETER {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("open PID %d: %w", id.PID, err)
	}
	var c, e, k, u windows.Filetime
	err = windows.GetProcessTimes(h, &c, &e, &k, &u)
	if err != nil || uint64(c.HighDateTime)<<32|uint64(c.LowDateTime) != id.Created || exited(h) {
		_ = windows.CloseHandle(h)
		return 0, nil
	}
	return h, nil
}

func exited(h windows.Handle) bool {
	s, err := windows.WaitForSingleObject(h, 0)
	return err == nil && s == windows.WAIT_OBJECT_0
}
