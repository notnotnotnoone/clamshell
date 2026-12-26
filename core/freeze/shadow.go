package freeze

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math/bits"
	"runtime"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	getSystemCpuSetInformation   = kernel32.NewProc("GetSystemCpuSetInformation")
	setProcessAffinityMask       = kernel32.NewProc("SetProcessAffinityMask")
	getProcessAffinityMask       = kernel32.NewProc("GetProcessAffinityMask")
	getActiveProcessorGroupCount = kernel32.NewProc("GetActiveProcessorGroupCount")
)

// Throttled is the undo record for ApplyThrottle: the values to put back. EcoOnly means that
// priority and affinity stay untouched, because an agent driving the process would time out.
type Throttled struct {
	ProcID
	Priority uint32 `json:"priority"`
	Affinity uint64 `json:"affinity"`      // 0 = unknown (legacy) or never pinned
	Eco      uint32 `json:"eco,omitempty"` // Chromium sets EcoQoS itself; 0 = Windows decides
	EcoOnly  bool   `json:"ecoOnly,omitempty"`
}

// Capture reads what ApplyThrottle would overwrite, without changing anything. Every browser
// is EcoOnly: an agent can start driving one at any time.
func Capture(id ProcID) (Throttled, error) {
	h, err := open(id, 0)
	if err != nil {
		return Throttled{}, fmt.Errorf("capture: %w", err)
	}
	defer windows.CloseHandle(h)
	if id.Created, _, err = times(h); err != nil {
		return Throttled{}, fmt.Errorf("capture %d: %w", id.PID, err)
	}
	class, err := windows.GetPriorityClass(h)
	if err != nil {
		return Throttled{}, fmt.Errorf("capture %d priority: %w", id.PID, err)
	}
	cur, sys, err := affinity(h)
	if err != nil {
		return Throttled{}, fmt.Errorf("capture %d affinity: %w", id.PID, err)
	}
	t := Throttled{ProcID: id, Priority: class, Affinity: cur, Eco: getEco(h), EcoOnly: IsBrowser(id.Name)}
	if pinned(cur, sys) && class == windows.IDLE_PRIORITY_CLASS {
		// Our own leftovers from a lost record. Recording them would make them permanent.
		t.Priority, t.Affinity, t.Eco = windows.NORMAL_PRIORITY_CLASS, sys, ecoDefault
	}
	if corePin() == 0 {
		t.Affinity = 0
	}
	return t, nil
}

// ApplyThrottle puts the process in EcoQoS and, unless t is EcoOnly, at idle priority on one
// efficiency core.
// t must come from Capture and be saved first. On error the originals are put back.
func ApplyThrottle(t Throttled) error {
	h, err := openToChange(t.ProcID, windows.PROCESS_SET_INFORMATION)
	if err != nil {
		return fmt.Errorf("throttle: %w", err)
	}
	defer windows.CloseHandle(h)
	if t.EcoOnly {
		err = restore(h, t) // lifts a pin left by a lost record
	}
	if err == nil {
		err = setEco(h, ecoOn)
	}
	if err == nil && !t.EcoOnly {
		err = windows.SetPriorityClass(h, windows.IDLE_PRIORITY_CLASS)
	}
	if err != nil {
		_ = restore(h, t)
		if hasExited(h) {
			err = ErrGone
		}
		return fmt.Errorf("throttle %d: %w", t.PID, err)
	}
	if t.EcoOnly {
		return nil
	}
	// The pin is a bonus: a job can forbid it, and EcoQoS plus idle still save power.
	if _, sys, err := affinity(h); err == nil && t.Affinity != 0 && corePin()&sys != 0 {
		_ = setAffinity(h, corePin())
	}
	return nil
}

// Unthrottle puts back exactly what t recorded, then frees children that were started
// while their parent was pinned and inherited the pin. It returns nil when the process is
// gone, but still frees the children it left behind.
func Unthrottle(t Throttled) error {
	h, err := open(t.ProcID, windows.PROCESS_SET_INFORMATION)
	if err == nil {
		defer windows.CloseHandle(h)
		if t.Created == 0 {
			t.Created, _, _ = times(h)
		}
		if err = restore(h, t); err != nil && hasExited(h) {
			err = nil
		}
	}
	if errors.Is(err, ErrGone) {
		err = nil
	}
	if err != nil {
		err = fmt.Errorf("unthrottle %d: %w", t.PID, err)
	}
	if t.Created == 0 || t.EcoOnly { // EcoQoS is not inherited
		return err
	}
	return errors.Join(err, freeDescendants(t))
}

// freeDescendants repeats because a child can start another one just before it is freed.
func freeDescendants(t Throttled) error {
	var errs []error
	for range 5 {
		procs, err := snapshot()
		if err != nil {
			return err
		}
		errs = nil
		freed := 0
		for _, p := range descendants(procs, t.ProcID) {
			ok, err := freeChild(ProcID{PID: p.pid, Created: p.created, Name: p.name}, t)
			if err != nil {
				errs = append(errs, fmt.Errorf("unthrottle child %d of %d: %w", p.pid, t.PID, err))
			}
			if ok {
				freed++
			}
		}
		if freed == 0 {
			break
		}
	}
	return errors.Join(errs...)
}

// freeChild restores a child only if it still carries exactly our pin.
func freeChild(id ProcID, root Throttled) (bool, error) {
	q, err := open(id, 0)
	if err != nil {
		return false, nil // gone, or unreadable so nothing says it is ours
	}
	defer windows.CloseHandle(q)
	cur, sys, err := affinity(q)
	if err != nil || !pinned(cur, sys) {
		return false, nil
	}
	want := Throttled{ProcID: id, Affinity: root.Affinity, Eco: getEco(q)}
	if want.Priority, err = windows.GetPriorityClass(q); err != nil {
		return false, nil
	}
	if want.Priority == windows.IDLE_PRIORITY_CLASS {
		want.Priority = inheritedPriority(root.Priority)
	}
	h, err := open(id, windows.PROCESS_SET_INFORMATION)
	if err == nil {
		defer windows.CloseHandle(h)
		err = restore(h, want)
	}
	if err != nil && (errors.Is(err, ErrGone) || hasExited(q)) {
		return false, nil
	}
	return err == nil, err
}

// inheritedPriority is the class Windows gives a child: only the low ones pass down.
func inheritedPriority(parent uint32) uint32 {
	if parent == windows.IDLE_PRIORITY_CLASS || parent == windows.BELOW_NORMAL_PRIORITY_CLASS {
		return parent
	}
	return windows.NORMAL_PRIORITY_CLASS
}

// restore tries every setting even when one fails, so a retry has less left to do.
func restore(h windows.Handle, t Throttled) error {
	if t.EcoOnly && !carriesOurThrottle(h) {
		if getEco(h) != ecoOn {
			return nil // the browser has changed it itself since, for a tab that came to the front
		}
		return setEco(h, t.Eco)
	}
	class := t.Priority
	if class == 0 {
		class = windows.NORMAL_PRIORITY_CLASS
	}
	errs := []error{setEco(h, t.Eco), windows.SetPriorityClass(h, class)}

	cur, sys, err := affinity(h)
	want := t.Affinity & sys
	if want == 0 {
		want = sys
		if t.Affinity == 0 && !pinned(cur, sys) {
			want = cur // no recorded mask and no pin of ours: not our business
		}
	}
	if err == nil && want != cur {
		err = setAffinity(h, want)
	}
	return errors.Join(append(errs, err)...)
}

func affinity(h windows.Handle) (cur, sys uint64, err error) {
	var p, s uintptr
	r, _, e := getProcessAffinityMask.Call(uintptr(h), uintptr(unsafe.Pointer(&p)), uintptr(unsafe.Pointer(&s)))
	if r == 0 {
		return 0, 0, e
	}
	return uint64(p), uint64(s), nil
}

func setAffinity(h windows.Handle, mask uint64) error {
	if r, _, e := setProcessAffinityMask.Call(uintptr(h), uintptr(mask)); r == 0 {
		return e
	}
	return nil
}

// pinned reports whether a mask is our pin. On a one-core system every mask looks like it.
func pinned(cur, sys uint64) bool {
	return cur != 0 && cur == corePin() && cur != sys
}

func carriesOurThrottle(h windows.Handle) bool {
	cur, sys, err := affinity(h)
	class, classErr := windows.GetPriorityClass(h)
	return err == nil && classErr == nil && pinned(cur, sys) && class == windows.IDLE_PRIORITY_CLASS
}

// corePin is the single-core mask for throttled processes, or 0 when pinning is unsafe.
var corePin = sync.OnceValue(func() uint64 {
	// With several processor groups an affinity mask locks the process into one group,
	// and no mask can undo that.
	if n, _, _ := getActiveProcessorGroupCount.Call(); uint16(n) > 1 {
		return 0
	}
	return 1 << pickEfficiencyCore(querySystemCpuSets(), runtime.NumCPU())
})

// cpuSetEntry holds the relevant fields parsed from SYSTEM_CPU_SET_INFORMATION.
type cpuSetEntry struct {
	Group           uint16
	LogicalIndex    uint8
	EfficiencyClass uint8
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
				Group:           binary.LittleEndian.Uint16(buf[off+12 : off+14]),
				LogicalIndex:    buf[off+14],
				EfficiencyClass: buf[off+18],
			})
		}
		off += size
	}
	return out
}

// pickEfficiencyCore selects one logical processor in group 0 with the lowest
// EfficiencyClass. Among ties it picks the highest index to stay away from core 0.
func pickEfficiencyCore(entries []cpuSetEntry, numCPU int) int {
	best := -1
	var minEff uint8
	for _, e := range entries {
		if e.Group != 0 || e.LogicalIndex >= 64 {
			continue
		}
		if best == -1 || e.EfficiencyClass < minEff || (e.EfficiencyClass == minEff && int(e.LogicalIndex) > best) {
			minEff = e.EfficiencyClass
			best = int(e.LogicalIndex)
		}
	}
	if best >= 0 {
		return best
	}
	return min(max(numCPU, 1), bits.UintSize) - 1
}

func querySystemCpuSets() []cpuSetEntry {
	var needed uint32
	_, _, _ = getSystemCpuSetInformation.Call(0, 0, uintptr(unsafe.Pointer(&needed)), 0, 0)
	if needed == 0 || needed > 1<<20 {
		return nil
	}
	buf := make([]byte, needed)
	r, _, _ := getSystemCpuSetInformation.Call(uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)), uintptr(unsafe.Pointer(&needed)), 0, 0)
	if r == 0 {
		return nil
	}
	return parseCpuSetBuffer(buf[:min(int(needed), len(buf))])
}
