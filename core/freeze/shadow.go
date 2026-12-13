package freeze

import (
	"encoding/binary"
	"fmt"
	"runtime"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	idlePriorityClass   = 0x00000040
	normalPriorityClass = 0x00000020

	processSetQuota               = 0x0100
	processTerminate              = 0x0001
	processQueryLimitedInfo       = 0x1000
	jobObjectCpuRateControlInfo   = 15
	jobObjectCpuRateControlEnable = 0x1
	jobObjectCpuRateControlHard   = 0x4

	// shadowCorePct is the target share of a single efficiency core (20%).
	shadowCorePct = 20
)

var (
	procGetSystemCpuSetInformation = kernel32.NewProc("GetSystemCpuSetInformation")
	procSetProcessAffinityMask     = kernel32.NewProc("SetProcessAffinityMask")
	procGetProcessAffinityMask     = kernel32.NewProc("GetProcessAffinityMask")
	procSetPriorityClass           = kernel32.NewProc("SetPriorityClass")
	procCreateJobObjectW           = kernel32.NewProc("CreateJobObjectW")
	procSetInformationJobObject    = kernel32.NewProc("SetInformationJobObject")
	procAssignProcessToJobObject   = kernel32.NewProc("AssignProcessToJobObject")
)

// cpuSetEntry holds the relevant fields parsed from SYSTEM_CPU_SET_INFORMATION.
type cpuSetEntry struct {
	ID              uint32
	Group           uint16
	LogicalIndex    uint8
	EfficiencyClass uint8
}

// jobObjectCpuRateControl matches Windows JOBOBJECT_CPU_RATE_CONTROL_INFORMATION.
type jobObjectCpuRateControl struct {
	ControlFlags uint32
	CpuRate      uint32
}

// ShadowRealm holds a Windows Job Object with a hard CPU rate cap (~20% of one
// core) and the single Efficiency core affinity mask used to banish throttled
// processes (e.g. fragile Electron apps) during Coma Mode.
type ShadowRealm struct {
	job        windows.Handle
	eCoreIndex int
	cpuRate    uint32 // hundredths of a percent of total system CPU
}

// parseCpuSetBuffer parses raw bytes returned by GetSystemCpuSetInformation.
func parseCpuSetBuffer(buf []byte) []cpuSetEntry {
	var out []cpuSetEntry
	off := 0
	for off+8 <= len(buf) {
		size := int(binary.LittleEndian.Uint32(buf[off : off+4]))
		typ := binary.LittleEndian.Uint32(buf[off+4 : off+8])
		if size < 8 || off+size > len(buf) {
			break
		}
		// CpuSetInformation == 0; fields through EfficiencyClass end at offset 19.
		if typ == 0 && size >= 20 {
			out = append(out, cpuSetEntry{
				ID:              binary.LittleEndian.Uint32(buf[off+8 : off+12]),
				Group:           binary.LittleEndian.Uint16(buf[off+12 : off+14]),
				LogicalIndex:    buf[off+14],
				EfficiencyClass: buf[off+18],
			})
		}
		off += size
	}
	return out
}

// pickEfficiencyCore selects one single logical processor in Group 0 with the
// lowest EfficiencyClass (E-core on hybrid Intel/ARM CPUs). Among ties it picks
// the highest LogicalIndex to stay away from Core 0.
func pickEfficiencyCore(entries []cpuSetEntry, numCPU int) int {
	bestIdx := -1
	var minEff uint8 = 255
	for _, e := range entries {
		if e.Group != 0 || e.LogicalIndex >= 64 {
			continue
		}
		if bestIdx == -1 || e.EfficiencyClass < minEff || (e.EfficiencyClass == minEff && int(e.LogicalIndex) > bestIdx) {
			minEff = e.EfficiencyClass
			bestIdx = int(e.LogicalIndex)
		}
	}
	if bestIdx >= 0 {
		return bestIdx
	}
	// Fallback for environments where GetSystemCpuSetInformation returns nothing:
	// pick the last logical processor in Group 0.
	if numCPU > 1 {
		if numCPU > 64 {
			return 63
		}
		return numCPU - 1
	}
	return 0
}

// computeSingleCoreCpuRate returns the Windows Job Object CpuRate (1..10000,
// in 0.01% units of total system CPU) corresponding to corePct% of 1 logical core.
func computeSingleCoreCpuRate(corePct, numCPU int) uint32 {
	if numCPU < 1 {
		numCPU = 1
	}
	if corePct < 1 {
		corePct = 1
	}
	if corePct > 100 {
		corePct = 100
	}
	rate := (corePct * 100) / numCPU
	if rate < 1 {
		rate = 1
	}
	if rate > 10000 {
		rate = 10000
	}
	return uint32(rate)
}

func querySystemCpuSets() []cpuSetEntry {
	var needed uint32
	_, _, _ = procGetSystemCpuSetInformation.Call(
		0,
		0,
		uintptr(unsafe.Pointer(&needed)),
		0,
		0,
	)
	if needed == 0 || needed > 1<<20 {
		return nil
	}
	buf := make([]byte, needed)
	r, _, _ := procGetSystemCpuSetInformation.Call(
		uintptr(unsafe.Pointer(&buf[0])),
		uintptr(len(buf)),
		uintptr(unsafe.Pointer(&needed)),
		0,
		0,
	)
	if r == 0 {
		return nil
	}
	if int(needed) < len(buf) {
		buf = buf[:needed]
	}
	return parseCpuSetBuffer(buf)
}

// NewShadowRealm creates a Job Object capped at 20% of 1 single efficiency core
// and identifies the target E-core. Call Release() on thaw to lift the cap and
// close the handle (processes are NOT killed on release).
func NewShadowRealm() (*ShadowRealm, error) {
	numCPU := runtime.NumCPU()
	eCore := pickEfficiencyCore(querySystemCpuSets(), numCPU)
	rate := computeSingleCoreCpuRate(shadowCorePct, numCPU)

	h, _, err := procCreateJobObjectW.Call(0, 0)
	if h == 0 {
		return nil, fmt.Errorf("CreateJobObjectW: %w", err)
	}
	job := windows.Handle(h)

	info := jobObjectCpuRateControl{
		ControlFlags: jobObjectCpuRateControlEnable | jobObjectCpuRateControlHard,
		CpuRate:      rate,
	}
	r, _, setErr := procSetInformationJobObject.Call(
		uintptr(job),
		uintptr(jobObjectCpuRateControlInfo),
		uintptr(unsafe.Pointer(&info)),
		unsafe.Sizeof(info),
	)
	if r == 0 {
		_ = windows.CloseHandle(job)
		return nil, fmt.Errorf("SetInformationJobObject(CpuRate=%d): %w", rate, setErr)
	}

	return &ShadowRealm{
		job:        job,
		eCoreIndex: eCore,
		cpuRate:    rate,
	}, nil
}

// CoreIndex returns the selected single efficiency core logical index.
func (s *ShadowRealm) CoreIndex() int {
	if s == nil {
		return 0
	}
	return s.eCoreIndex
}

// CpuRate returns the Job Object hard cap in 0.01% units of total CPU.
func (s *ShadowRealm) CpuRate() uint32 {
	if s == nil {
		return 0
	}
	return s.cpuRate
}

// Banish puts pid into EcoQoS, IDLE_PRIORITY_CLASS, pins it to the single
// efficiency core, and assigns it to the 20%-of-1-core Job Object.
func (s *ShadowRealm) Banish(pid int) error {
	// Always apply EcoQoS first.
	ecoErr := SetEcoQoS(pid, true)

	// Pin to 1 single E-core + drop to Idle priority.
	h, err := windows.OpenProcess(processSetInformation|processQueryLimitedInfo, false, uint32(pid))
	if err == nil {
		defer windows.CloseHandle(h)
		_, _, _ = procSetPriorityClass.Call(uintptr(h), uintptr(idlePriorityClass))
		if s != nil && s.eCoreIndex >= 0 && s.eCoreIndex < 64 {
			mask := uintptr(1) << uint(s.eCoreIndex)
			_, _, _ = procSetProcessAffinityMask.Call(uintptr(h), mask)
		}
	}

	// Assign to the 20%-of-1-core hard-cap Job Object (best-effort; nested jobs
	// are supported on Win10/11, though some protected processes may refuse).
	if s != nil && s.job != 0 {
		if jh, jerr := windows.OpenProcess(processSetQuota|processTerminate, false, uint32(pid)); jerr == nil {
			_, _, _ = procAssignProcessToJobObject.Call(uintptr(s.job), uintptr(jh))
			_ = windows.CloseHandle(jh)
		}
	}

	return ecoErr
}

// Release lifts the Job Object CPU rate cap and closes the handle without
// terminating any assigned processes.
func (s *ShadowRealm) Release() {
	if s == nil || s.job == 0 {
		return
	}
	off := jobObjectCpuRateControl{ControlFlags: 0}
	_, _, _ = procSetInformationJobObject.Call(
		uintptr(s.job),
		uintptr(jobObjectCpuRateControlInfo),
		uintptr(unsafe.Pointer(&off)),
		unsafe.Sizeof(off),
	)
	_ = windows.CloseHandle(s.job)
	s.job = 0
}

// RestoreThrottled undoes Banish for pid: disables EcoQoS, restores
// NORMAL_PRIORITY_CLASS, and restores full system CPU affinity.
func RestoreThrottled(pid int) error {
	ecoErr := SetEcoQoS(pid, false)

	h, err := windows.OpenProcess(processSetInformation|processQueryLimitedInfo, false, uint32(pid))
	if err == nil {
		defer windows.CloseHandle(h)
		_, _, _ = procSetPriorityClass.Call(uintptr(h), uintptr(normalPriorityClass))
		var procMask, sysMask uintptr
		if r, _, _ := procGetProcessAffinityMask.Call(
			uintptr(h),
			uintptr(unsafe.Pointer(&procMask)),
			uintptr(unsafe.Pointer(&sysMask)),
		); r != 0 && sysMask != 0 {
			_, _, _ = procSetProcessAffinityMask.Call(uintptr(h), sysMask)
		}
	}

	return ecoErr
}
