package power

import (
	"math"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// MemStats holds physical RAM usage in gigabytes and percentage.
type MemStats struct {
	UsedGB  float64
	TotalGB float64
	UsedPct int
}

type memoryStatusEx struct {
	Length               uint32
	MemoryLoad           uint32
	TotalPhys            uint64
	AvailPhys            uint64
	TotalPageFile        uint64
	AvailPageFile        uint64
	TotalVirtual         uint64
	AvailVirtual         uint64
	AvailExtendedVirtual uint64
}

var (
	cpuMu      sync.Mutex
	hasPrevCPU bool
	prevIdle   uint64
	prevKernel uint64
	prevUser   uint64
	lastCPUPct int
)

func fileTimeToUint64(ft windows.Filetime) uint64 {
	return uint64(ft.HighDateTime)<<32 | uint64(ft.LowDateTime)
}

func readSystemTimes() (idle, kernel, user uint64, err error) {
	k32 := windows.NewLazySystemDLL("kernel32.dll")
	fn := k32.NewProc("GetSystemTimes")
	var id, kn, us windows.Filetime
	r, _, e := fn.Call(
		uintptr(unsafe.Pointer(&id)),
		uintptr(unsafe.Pointer(&kn)),
		uintptr(unsafe.Pointer(&us)),
	)
	if r == 0 {
		if e != nil {
			return 0, 0, 0, e
		}
		return 0, 0, 0, windows.Errno(1)
	}
	return fileTimeToUint64(id), fileTimeToUint64(kn), fileTimeToUint64(us), nil
}

// CPULoadPct returns total system CPU utilization in [0, 100].
// On the very first call, it samples across 120ms; subsequent calls compute deltas immediately.
func CPULoadPct() (int, error) {
	cpuMu.Lock()
	defer cpuMu.Unlock()

	if !hasPrevCPU {
		id, kn, us, err := readSystemTimes()
		if err != nil {
			return 0, err
		}
		prevIdle, prevKernel, prevUser = id, kn, us
		hasPrevCPU = true
		time.Sleep(120 * time.Millisecond)
	}

	id, kn, us, err := readSystemTimes()
	if err != nil {
		return lastCPUPct, err
	}

	dIdle := id - prevIdle
	dKernel := kn - prevKernel
	dUser := us - prevUser
	total := dKernel + dUser
	if total == 0 {
		return lastCPUPct, nil
	}

	// On Windows, kernel time includes idle time.
	var busy uint64
	if total > dIdle {
		busy = total - dIdle
	}
	pct := int(math.Round(float64(busy) * 100.0 / float64(total)))
	if pct < 0 {
		pct = 0
	}
	if pct > 100 {
		pct = 100
	}
	prevIdle, prevKernel, prevUser = id, kn, us
	lastCPUPct = pct
	return pct, nil
}

// ReadMemory returns physical RAM used/total in GB and percent used via GlobalMemoryStatusEx.
func ReadMemory() (MemStats, error) {
	k32 := windows.NewLazySystemDLL("kernel32.dll")
	fn := k32.NewProc("GlobalMemoryStatusEx")
	var ms memoryStatusEx
	ms.Length = uint32(unsafe.Sizeof(ms))
	r, _, e := fn.Call(uintptr(unsafe.Pointer(&ms)))
	if r == 0 {
		if e != nil {
			return MemStats{}, e
		}
		return MemStats{}, windows.Errno(1)
	}
	const gib = 1024.0 * 1024.0 * 1024.0
	used := ms.TotalPhys - ms.AvailPhys
	return MemStats{
		UsedGB:  float64(used) / gib,
		TotalGB: float64(ms.TotalPhys) / gib,
		UsedPct: int(ms.MemoryLoad),
	}, nil
}
