package proc

import (
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Info is live process info for eligibility.
type Info struct {
	PID     int
	Name    string
	ExePath string
	PPID    int
}

// List enumerates processes via Toolhelp snapshot. No mutation.
func List() ([]Info, error) {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil, err
	}
	defer windows.CloseHandle(snap)
	var out []Info
	var pe windows.ProcessEntry32
	pe.Size = uint32(unsafe.Sizeof(pe))
	// NOTE: x/sys Size field handling differs by version; use loop with first/next.
	if err := windows.Process32First(snap, &pe); err != nil {
		return nil, err
	}
	for {
		name := windows.UTF16ToString(pe.ExeFile[:])
		out = append(out, Info{PID: int(pe.ProcessID), Name: name, PPID: int(pe.ParentProcessID)})
		if err := windows.Process32Next(snap, &pe); err != nil {
			break
		}
	}
	// Best-effort exe paths (skip failures, keep Name).
	for i := range out {
		if p := exePath(out[i].PID); p != "" {
			out[i].ExePath = p
		}
	}
	return out, nil
}

func exePath(pid int) string {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return ""
	}
	defer windows.CloseHandle(h)
	var buf [windows.MAX_PATH]uint16
	n := uint32(len(buf))
	if err := windows.QueryFullProcessImageName(h, 0, &buf[0], &n); err != nil {
		return ""
	}
	s := windows.UTF16ToString(buf[:n])
	return strings.TrimSpace(s)
}

var osShellHosts = map[string]bool{
	"explorer": true,
	"wininit":  true,
	"services": true,
	"svchost":  true,
	"userinit": true,
	"csrss":    true,
	"smss":     true,
	"winlogon": true,
	"system":   true,
}

func normProcName(name string) string {
	return strings.ToLower(strings.TrimSuffix(strings.TrimSpace(name), ".exe"))
}

func indexByPID(procs []Info) map[int]Info {
	byPid := make(map[int]Info, len(procs))
	for _, p := range procs {
		byPid[p.PID] = p
	}
	return byPid
}

// AncestorsFrom returns a set of PIDs in selfPID's ancestor chain (self up to root)
// using an existing process snapshot.
func AncestorsFrom(procs []Info, selfPID int) map[int]bool {
	m := map[int]bool{}
	if selfPID == 0 {
		return m
	}
	byPid := indexByPID(procs)
	cur := selfPID
	for i := 0; i < 64 && cur != 0; i++ {
		m[cur] = true
		p, ok := byPid[cur]
		if !ok || p.PPID == cur || m[p.PPID] {
			break
		}
		cur = p.PPID
	}
	return m
}

// ChildrenFrom returns PIDs whose ancestor chain hits any PID in roots
// using an existing process snapshot.
func ChildrenFrom(procs []Info, roots map[int]bool) map[int]bool {
	out := map[int]bool{}
	if len(roots) == 0 {
		return out
	}
	byPid := indexByPID(procs)
	for _, p := range procs {
		cur := p.PPID
		for i := 0; i < 64 && cur != 0; i++ {
			if roots[cur] {
				out[p.PID] = true
				break
			}
			nxt, ok := byPid[cur]
			if !ok || nxt.PPID == cur {
				break
			}
			cur = nxt.PPID
		}
	}
	return out
}

// ProtectedRoots computes both:
//   - ancestors: all PIDs from selfPID up to the process tree root (used for IsAncestor)
//   - childRoots: only selfPID and shell/terminal/agent ancestors, stopping before
//     OS/shell-host processes (explorer.exe, wininit.exe, services.exe, etc.) so
//     unrelated GUI apps spawned by explorer.exe are not marked as Protected descendants.
func ProtectedRoots(procs []Info, selfPID int) (ancestors map[int]bool, childRoots map[int]bool) {
	ancestors = AncestorsFrom(procs, selfPID)
	childRoots = map[int]bool{}
	if selfPID == 0 {
		return ancestors, childRoots
	}
	byPid := indexByPID(procs)
	cur := selfPID
	for i := 0; i < 64 && cur != 0; i++ {
		p, ok := byPid[cur]
		if !ok {
			if cur == selfPID {
				childRoots[cur] = true
			}
			break
		}
		if osShellHosts[normProcName(p.Name)] {
			break
		}
		childRoots[cur] = true
		if p.PPID == cur || childRoots[p.PPID] {
			break
		}
		cur = p.PPID
	}
	return ancestors, childRoots
}

// Ancestors returns map of PIDs in current lineage (self up to root).
func Ancestors() map[int]bool {
	self := int(windows.GetCurrentProcessId())
	procs, err := List()
	if err != nil {
		return map[int]bool{self: true}
	}
	return AncestorsFrom(procs, self)
}

// ChildrenOf returns PIDs whose ancestor chain hits any of roots.
func ChildrenOf(roots map[int]bool) map[int]bool {
	procs, err := List()
	if err != nil {
		return map[int]bool{}
	}
	return ChildrenFrom(procs, roots)
}
