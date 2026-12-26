package proc

import (
	"fmt"
	"path/filepath"
	"runtime"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"clamshell/core/freeze"
)

// Info is one live process. Fields that could not be read stay empty.
type Info struct {
	PID     int
	PPID    int
	Name    string
	ExePath string
	Created uint64 // creation FILETIME; with PID it identifies the process
	Session uint32
	CmdLine string
	Console bool // console-subsystem program, or one whose exe could not be inspected
	CPU     time.Duration
}

// ID returns the identity used to freeze, throttle or kill this exact process.
func (p Info) ID() freeze.ProcID {
	return freeze.ProcID{PID: p.PID, Created: p.Created, Name: p.Name}
}

// List reads every process in one system snapshot. It changes nothing.
func List() ([]Info, error) {
	out, err := snapshot()
	if err != nil {
		return nil, err
	}
	detailsMu.Lock()
	defer detailsMu.Unlock()
	fresh := make(map[freeze.ProcID]details, len(out))
	for i := range out {
		p := &out[i]
		id := freeze.ProcID{PID: p.PID, Created: p.Created}
		d, ok := detailsCache[id]
		if !ok {
			d = readDetails(*p)
		}
		if d.exePath != "" && d.cmdLine != "" { // retry the ones that were still starting up
			fresh[id] = d
		}
		p.ExePath, p.CmdLine, p.Console = d.exePath, d.cmdLine, d.console
	}
	detailsCache = fresh
	return out, nil
}

// details never change while a process lives, and reading them needs a handle to each
// process, so a host that lists every few seconds keeps them.
type details struct {
	exePath, cmdLine string
	console          bool
}

var (
	detailsMu    sync.Mutex
	detailsCache map[freeze.ProcID]details
)

func snapshot() ([]Info, error) {
	size := uint32(1 << 20)
	for range 8 {
		buf := make([]uint64, (size+7)/8) // uint64 keeps the structs aligned
		var need uint32
		err := windows.NtQuerySystemInformation(windows.SystemProcessInformation, unsafe.Pointer(&buf[0]), uint32(len(buf)*8), &need)
		if err == windows.STATUS_INFO_LENGTH_MISMATCH {
			size = max(size, need) + 1<<18
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("list processes: %w", err)
		}
		var out []Info
		for at := unsafe.Pointer(&buf[0]); ; {
			p := (*windows.SYSTEM_PROCESS_INFORMATION)(at)
			// Without threads it has already exited and only lingers because someone holds a handle.
			if p.NumberOfThreads > 0 {
				out = append(out, Info{
					PID:     int(p.UniqueProcessID),
					PPID:    int(p.InheritedFromUniqueProcessID),
					Name:    p.ImageName.String(),
					Created: uint64(p.CreateTime),
					Session: p.SessionID,
					CPU:     time.Duration(p.KernelTime+p.UserTime) * 100, // 100ns units
				})
			}
			if p.NextEntryOffset == 0 {
				break
			}
			at = unsafe.Add(at, p.NextEntryOffset)
		}
		runtime.KeepAlive(buf)
		return out, nil
	}
	return nil, fmt.Errorf("list processes: buffer kept growing")
}

func readDetails(p Info) (d details) {
	if p.PID <= 4 {
		return d
	}
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(p.PID))
	if err != nil {
		return d
	}
	defer windows.CloseHandle(h)
	// The PID may have been reused since the snapshot. Mixing two processes would be worse than no details.
	var c, e, k, u windows.Filetime
	if windows.GetProcessTimes(h, &c, &e, &k, &u) != nil || uint64(c.HighDateTime)<<32|uint64(c.LowDateTime) != p.Created {
		return d
	}
	d.exePath, d.cmdLine = exePath(h), cmdLine(h)
	d.console = d.exePath != "" && isConsole(d.exePath)
	return d
}

func exePath(h windows.Handle) string {
	for size := uint32(windows.MAX_PATH); size <= 1<<16; size *= 4 {
		buf := make([]uint16, size)
		n := size
		err := windows.QueryFullProcessImageName(h, 0, &buf[0], &n)
		if err == nil {
			return filepath.Clean(windows.UTF16ToString(buf[:n]))
		}
		if err != windows.ERROR_INSUFFICIENT_BUFFER {
			return ""
		}
	}
	return ""
}

func cmdLine(h windows.Handle) string {
	size := uint32(1024)
	for range 5 {
		buf := make([]uint64, (size+7)/8)
		got := uint32(len(buf) * 8)
		var need uint32
		err := windows.NtQueryInformationProcess(h, windows.ProcessCommandLineInformation, unsafe.Pointer(&buf[0]), got, &need)
		if err == nil {
			s := (*windows.NTUnicodeString)(unsafe.Pointer(&buf[0])).String()
			runtime.KeepAlive(buf)
			return s
		}
		// The length is a 16-bit byte count, so anything far beyond 64 KB is a bogus answer.
		if need <= got || need > 1<<17 {
			return ""
		}
		size = need
	}
	return ""
}

func indexByPID(procs []Info) map[int]Info {
	byPID := make(map[int]Info, len(procs))
	for _, p := range procs {
		byPID[p.PID] = p
	}
	return byPID
}

// StartedBy reports whether parent really started p. PPID is only a number: when the
// process that holds it is younger than p, the real parent is gone and its PID was reused.
func (p Info) StartedBy(parent Info) bool {
	return p.PPID == parent.PID && p.PPID != 0 && p.PPID != p.PID &&
		(p.Created == 0 || parent.Created == 0 || parent.Created <= p.Created)
}

func parentOf(byPID map[int]Info, p Info) (Info, bool) {
	parent, ok := byPID[p.PPID]
	if !ok || !p.StartedBy(parent) {
		return Info{}, false
	}
	return parent, true
}

// AncestorsFrom returns selfPID and its live ancestors up to the root.
func AncestorsFrom(procs []Info, selfPID int) map[int]bool {
	if selfPID == 0 {
		return map[int]bool{}
	}
	return ancestors(indexByPID(procs), selfPID)
}

func ancestors(byPID map[int]Info, pid int) map[int]bool {
	m := map[int]bool{pid: true}
	for p, ok := byPID[pid]; ok; {
		p, ok = parentOf(byPID, p)
		if !ok || m[p.PID] {
			break
		}
		m[p.PID] = true
	}
	return m
}

// ChildrenFrom returns the PIDs that descend from any PID in roots.
func ChildrenFrom(procs []Info, roots map[int]bool) map[int]bool {
	out := map[int]bool{}
	if len(roots) == 0 {
		return out
	}
	byPID := indexByPID(procs)
	for _, p := range procs {
		seen := map[int]bool{p.PID: true}
		for cur, ok := parentOf(byPID, p); ok && !seen[cur.PID]; cur, ok = parentOf(byPID, cur) {
			if roots[cur.PID] {
				out[p.PID] = true
				break
			}
			seen[cur.PID] = true
		}
	}
	return out
}

// ProtectedRoots computes both:
//   - ancestors: selfPID and everything above it.
//   - childRoots: self plus its shell/terminal/agent ancestors, stopping before
//     OS/shell-host processes (explorer.exe, services.exe, etc.) so unrelated GUI
//     apps spawned by explorer.exe are not marked as protected descendants. Every
//     running agent runtime is also a root so its helper processes (language
//     servers, MCP servers, sidecars) stay protected even when the agent was
//     opened separately from coma (e.g. as a sibling app).
func ProtectedRoots(procs []Info, selfPID int) (ancestors map[int]bool, childRoots map[int]bool) {
	ancestors = AncestorsFrom(procs, selfPID)
	childRoots = map[int]bool{}
	if selfPID == 0 {
		return ancestors, childRoots
	}
	childRoots[selfPID] = true
	byPID := indexByPID(procs)
	for cur, ok := parentOf(byPID, byPID[selfPID]); ok && !childRoots[cur.PID]; cur, ok = parentOf(byPID, cur) {
		if shellHosts[freeze.NormName(cur.Name)] {
			break
		}
		childRoots[cur.PID] = true
	}
	for _, p := range procs {
		if isAgentRuntime(p) {
			childRoots[p.PID] = true
		}
	}
	return ancestors, childRoots
}
