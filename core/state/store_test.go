package state

import (
	"path/filepath"
	"testing"
)

func TestRoundTrip(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, ".coma-state.json")
	want := File{
		OriginalPlan: "aaa",
		ComaPlan:     "bbb",
		Frozen:       []int{1, 2},
		Throttled:    []int{3, 4, 5},
		DaemonPID:    4242,
		Mode:         "coma",
		At:           "x",
	}
	if err := Write(p, want); err != nil {
		t.Fatal(err)
	}
	got, err := Read(p)
	if err != nil {
		t.Fatal(err)
	}
	if got.OriginalPlan != "aaa" || len(got.Frozen) != 2 || len(got.Throttled) != 3 || got.DaemonPID != 4242 || got.Mode != "coma" {
		t.Fatalf("roundtrip = %+v", got)
	}
}

func TestMissing(t *testing.T) {
	if _, err := Read(filepath.Join(t.TempDir(), "nope.json")); err == nil {
		t.Fatal("want error for missing")
	}
}
