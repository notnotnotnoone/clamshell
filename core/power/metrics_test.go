package power

import "testing"

func TestCPULoadAndMemorySmoke(t *testing.T) {
	pct, err := CPULoadPct()
	if err != nil {
		t.Fatalf("CPULoadPct failed: %v", err)
	}
	if pct < 0 || pct > 100 {
		t.Fatalf("CPULoadPct out of range: %d", pct)
	}

	mem, err := ReadMemory()
	if err != nil {
		t.Fatalf("ReadMemory failed: %v", err)
	}
	t.Logf("live cpu=%d%% mem=%.1f/%.1f GB (%d%%)", pct, mem.UsedGB, mem.TotalGB, mem.UsedPct)
	if mem.TotalGB <= 0 || mem.UsedGB <= 0 || mem.UsedPct < 0 || mem.UsedPct > 100 {
		t.Fatalf("unexpected memory stats: %+v", mem)
	}
}
