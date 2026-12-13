package freeze

import (
	"os/exec"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

var procGetPriorityClass = kernel32.NewProc("GetPriorityClass")

func TestPickEfficiencyCore(t *testing.T) {
	// Hybrid CPU: P-cores (eff=1) at 0..7, E-cores (eff=0) at 8..15.
	var hybrid []cpuSetEntry
	for i := 0; i < 8; i++ {
		hybrid = append(hybrid, cpuSetEntry{Group: 0, LogicalIndex: uint8(i), EfficiencyClass: 1})
	}
	for i := 8; i < 16; i++ {
		hybrid = append(hybrid, cpuSetEntry{Group: 0, LogicalIndex: uint8(i), EfficiencyClass: 0})
	}
	if got := pickEfficiencyCore(hybrid, 16); got != 15 {
		t.Fatalf("hybrid E-core: got %d, want 15", got)
	}

	// Homogeneous CPU: all eff=0 at 0..7 -> picks last core (7) to stay off Core 0.
	var homo []cpuSetEntry
	for i := 0; i < 8; i++ {
		homo = append(homo, cpuSetEntry{Group: 0, LogicalIndex: uint8(i), EfficiencyClass: 0})
	}
	if got := pickEfficiencyCore(homo, 8); got != 7 {
		t.Fatalf("homogeneous core: got %d, want 7", got)
	}

	// Empty entries fallback.
	if got := pickEfficiencyCore(nil, 12); got != 11 {
		t.Fatalf("fallback core: got %d, want 11", got)
	}
}

func TestComputeSingleCoreCpuRate(t *testing.T) {
	if got := computeSingleCoreCpuRate(20, 16); got != 125 {
		t.Fatalf("20%% of 1/16 cores: got %d, want 125", got)
	}
	if got := computeSingleCoreCpuRate(20, 20); got != 100 {
		t.Fatalf("20%% of 1/20 cores: got %d, want 100", got)
	}
	if got := computeSingleCoreCpuRate(20, 1); got != 2000 {
		t.Fatalf("20%% of 1/1 core: got %d, want 2000", got)
	}
}

func TestShadowRealmLabRat(t *testing.T) {
	cmd := exec.Command("notepad.exe")
	if err := cmd.Start(); err != nil {
		t.Fatalf("start lab-rat notepad.exe: %v", err)
	}
	defer func() {
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		_ = cmd.Wait()
	}()

	pid := cmd.Process.Pid

	shadow, err := NewShadowRealm()
	if err != nil {
		t.Fatalf("NewShadowRealm: %v", err)
	}
	defer shadow.Release()

	if err := shadow.Banish(pid); err != nil {
		t.Fatalf("Banish(%d): %v", pid, err)
	}

	h, err := windows.OpenProcess(processQueryLimitedInfo, false, uint32(pid))
	if err != nil {
		t.Fatalf("OpenProcess(%d): %v", pid, err)
	}
	defer windows.CloseHandle(h)

	var procMask, sysMask uintptr
	if r, _, e := procGetProcessAffinityMask.Call(
		uintptr(h),
		uintptr(unsafe.Pointer(&procMask)),
		uintptr(unsafe.Pointer(&sysMask)),
	); r == 0 {
		t.Fatalf("GetProcessAffinityMask: %v", e)
	}
	wantMask := uintptr(1) << uint(shadow.CoreIndex())
	if procMask != wantMask {
		t.Fatalf("banished affinity mask = 0x%x, want 0x%x (E-core %d)", procMask, wantMask, shadow.CoreIndex())
	}

	prio, _, _ := procGetPriorityClass.Call(uintptr(h))
	if prio != idlePriorityClass {
		t.Fatalf("banished priority class = 0x%x, want IDLE (0x%x)", prio, idlePriorityClass)
	}

	// Restore + release: process must survive and return to normal affinity & priority.
	if err := RestoreThrottled(pid); err != nil {
		t.Fatalf("RestoreThrottled(%d): %v", pid, err)
	}
	shadow.Release()

	if r, _, e := procGetProcessAffinityMask.Call(
		uintptr(h),
		uintptr(unsafe.Pointer(&procMask)),
		uintptr(unsafe.Pointer(&sysMask)),
	); r == 0 {
		t.Fatalf("GetProcessAffinityMask after restore: %v", e)
	}
	if procMask != sysMask {
		t.Fatalf("restored affinity mask = 0x%x, want system mask 0x%x", procMask, sysMask)
	}

	prio, _, _ = procGetPriorityClass.Call(uintptr(h))
	if prio != normalPriorityClass {
		t.Fatalf("restored priority class = 0x%x, want NORMAL (0x%x)", prio, normalPriorityClass)
	}
}
