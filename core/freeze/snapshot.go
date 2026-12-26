package freeze

import (
	"fmt"
	"runtime"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	threadStateWaiting  = 5
	waitReasonSuspended = 5
	waitReasonWrSuspend = 12
)

// systemThread matches SYSTEM_THREAD_INFORMATION.
type systemThread struct {
	KernelTime, UserTime, CreateTime int64
	WaitTime                         uint32
	StartAddress                     uintptr
	ProcessID, ThreadID              uintptr
	Priority, BasePriority           int32
	ContextSwitches                  uint32
	State                            uint32
	WaitReason                       uint32
}

type procInfo struct {
	pid, ppid int
	created   uint64
	name      string
	oldestTID uint32
	allFrozen bool // every thread is parked in a suspended wait
}

// snapshot lists every process without opening any, so it also covers protected ones.
func snapshot() ([]procInfo, error) {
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
			return nil, fmt.Errorf("process snapshot: %w", err)
		}
		out := parseSnapshot(unsafe.Pointer(&buf[0]))
		runtime.KeepAlive(buf)
		return out, nil
	}
	return nil, fmt.Errorf("process snapshot: buffer kept growing")
}

func parseSnapshot(at unsafe.Pointer) []procInfo {
	var out []procInfo
	for {
		p := (*windows.SYSTEM_PROCESS_INFORMATION)(at)
		info := procInfo{
			pid:     int(p.UniqueProcessID),
			ppid:    int(p.InheritedFromUniqueProcessID),
			created: uint64(p.CreateTime),
			name:    p.ImageName.String(),
		}
		if n := p.NumberOfThreads; n > 0 {
			threads := unsafe.Slice((*systemThread)(unsafe.Add(at, unsafe.Sizeof(*p))), n)
			info.allFrozen = true
			oldest := &threads[0]
			for i := range threads {
				t := &threads[i]
				if t.CreateTime < oldest.CreateTime {
					oldest = t
				}
				if t.State != threadStateWaiting || (t.WaitReason != waitReasonSuspended && t.WaitReason != waitReasonWrSuspend) {
					info.allFrozen = false
				}
			}
			info.oldestTID = uint32(oldest.ThreadID)
		}
		out = append(out, info)
		if p.NextEntryOffset == 0 {
			return out
		}
		at = unsafe.Add(at, p.NextEntryOffset)
	}
}

func find(pid int) (procInfo, bool) {
	procs, err := snapshot()
	if err != nil {
		return procInfo{}, false
	}
	for _, p := range procs {
		if p.pid == pid {
			return p, true
		}
	}
	return procInfo{}, false
}

// descendants returns the live processes below root. A parent PID alone proves nothing
// because PIDs are reused, so a child must be younger than its parent and older than
// whoever took over the parent's PID.
func descendants(procs []procInfo, root ProcID) []procInfo {
	created := make(map[int]uint64, len(procs))
	children := make(map[int][]procInfo)
	for _, p := range procs {
		created[p.pid] = p.created
		children[p.ppid] = append(children[p.ppid], p)
	}
	var out []procInfo
	seen := map[int]bool{root.PID: true}
	queue := []procInfo{{pid: root.PID, created: root.Created}}
	for len(queue) > 0 {
		parent := queue[0]
		queue = queue[1:]
		holder, held := created[parent.pid]
		reused := held && holder != parent.created
		for _, c := range children[parent.pid] {
			if seen[c.pid] || c.created < parent.created || (reused && c.created >= holder) {
				continue
			}
			seen[c.pid] = true
			out = append(out, c)
			queue = append(queue, c)
		}
	}
	return out
}
