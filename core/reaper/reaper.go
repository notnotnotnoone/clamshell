package reaper

import (
	"fmt"
	"os/exec"
	"strings"
	"time"

	"clamshell/core/freeze"
)

// Candidate describes a process evaluated by Reaper.
type Candidate struct {
	PID        int
	Name       string
	IsSelf     bool
	IsAncestor bool
	IsChild    bool
}

var reapableNames = map[string]bool{
	"chrome":   true,
	"chromium": true,
	"msedge":   true,
	"node":     true,
	"vite":     true,
	"next":     true,
}

func normName(name string) string {
	return strings.ToLower(strings.TrimSuffix(strings.TrimSpace(name), ".exe"))
}

func isEligible(c Candidate) bool {
	if c.PID <= 4 || c.IsSelf || c.IsAncestor || !c.IsChild {
		return false
	}
	name := normName(c.Name)
	if freeze.IsAgent(name) {
		return false
	}
	return reapableNames[name]
}

// Reaper tracks first-seen timestamps of candidate descendant processes and
// selects zombies that stay alive for at least the configured threshold.
type Reaper struct {
	firstSeen map[int]time.Time
}

// New returns an initialized Reaper.
func New() *Reaper {
	return &Reaper{
		firstSeen: make(map[int]time.Time),
	}
}

// Tick updates tracked candidates with now, prunes PIDs no longer present (or no
// longer eligible), and returns candidates that have been alive >= threshold.
func (r *Reaper) Tick(now time.Time, candidates []Candidate, threshold time.Duration) []Candidate {
	if r.firstSeen == nil {
		r.firstSeen = make(map[int]time.Time)
	}
	present := make(map[int]bool, len(candidates))
	var zombies []Candidate
	for _, c := range candidates {
		if !isEligible(c) {
			continue
		}
		if present[c.PID] {
			continue
		}
		present[c.PID] = true
		seenAt, ok := r.firstSeen[c.PID]
		if !ok {
			r.firstSeen[c.PID] = now
			seenAt = now
		}
		if now.Sub(seenAt) >= threshold {
			zombies = append(zombies, c)
		}
	}
	for pid := range r.firstSeen {
		if !present[pid] {
			delete(r.firstSeen, pid)
		}
	}
	return zombies
}

// KillTree forcibly terminates pid and its descendant process tree via taskkill.
func KillTree(pid int) error {
	if pid <= 4 {
		return fmt.Errorf("refusing to kill protected PID %d", pid)
	}
	out, err := exec.Command("taskkill", "/PID", fmt.Sprint(pid), "/T", "/F").CombinedOutput()
	if err != nil {
		return fmt.Errorf("taskkill /PID %d /T /F: %v: %s", pid, err, strings.TrimSpace(string(out)))
	}
	return nil
}
