package state

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"testing"
	"time"

	"golang.org/x/sys/windows"

	"clamshell/core/freeze"
)

func sample() File {
	return File{
		Version:      Version,
		OriginalPlan: "aaa",
		ComaPlan:     "bbb",
		Frozen:       []freeze.ProcID{{PID: 1, Created: 1<<63 + 1, Name: "a.exe"}, {PID: 2, Created: 5}},
		Throttled:    []freeze.Throttled{{ProcID: freeze.ProcID{PID: 3, Created: 9}, Priority: 0x20, Affinity: 1<<64 - 1}},
		Host:         freeze.ProcID{PID: 42, Created: 7},
		Boot:         "b", Mode: "coma", At: "x", Trigger: "lid", Attempts: 1,
	}
}

func TestRoundTripCreatesDirectory(t *testing.T) {
	p := filepath.Join(t.TempDir(), "new", "dir", "state.json")
	if err := Write(p, sample()); err != nil {
		t.Fatal(err)
	}
	got, err := Read(p)
	if err != nil || !reflect.DeepEqual(got, sample()) {
		t.Fatalf("got %+v, %v", got, err)
	}
}

func TestReadOldFormat(t *testing.T) {
	p := filepath.Join(t.TempDir(), "state.json")
	old := `{"originalPlan":"aaa","comaPlan":"bbb","frozen":[1,2],"throttled":[3],"daemonPid":42,"mode":"deep-coma","at":"x"}`
	if err := os.WriteFile(p, []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := Read(p)
	want := File{
		OriginalPlan: "aaa", ComaPlan: "bbb", Mode: "deep-coma", At: "x",
		Frozen:    []freeze.ProcID{{PID: 1}, {PID: 2}},
		Throttled: []freeze.Throttled{{ProcID: freeze.ProcID{PID: 3}}},
		Host:      freeze.ProcID{PID: 42},
	}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, %v", got, err)
	}
}

func TestReadErrors(t *testing.T) {
	p := filepath.Join(t.TempDir(), "state.json")
	if _, err := Read(p); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("missing: %v", err)
	}
	for _, body := range []string{"", "\x00\x00\x00\x00", `{"frozen":[1,`, `{"frozen":["x"]}`, `[]`, `{"throttled":[{"pid":"x"}]}`} {
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := Read(p); !errors.Is(err, ErrCorrupt) {
			t.Errorf("%q: %v", body, err)
		}
	}
	bad, err := SetAside(p)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(bad); err != nil {
		t.Fatal(err)
	}
	if err := Remove(p); err != nil {
		t.Fatalf("removing a missing file: %v", err)
	}
}

// Antivirus opens new files without sharing them.
func TestRetriesSharingViolation(t *testing.T) {
	p := filepath.Join(t.TempDir(), "state.json")
	hold := func() {
		t.Helper()
		name, _ := windows.UTF16PtrFromString(p)
		h, err := windows.CreateFile(name, windows.GENERIC_READ, 0, nil, windows.OPEN_EXISTING, 0, 0)
		if err != nil {
			t.Fatal(err)
		}
		time.AfterFunc(100*time.Millisecond, func() { _ = windows.CloseHandle(h) })
	}
	if err := Write(p, File{}); err != nil {
		t.Fatal(err)
	}
	hold()
	if err := Write(p, sample()); err != nil {
		t.Fatal("write:", err)
	}
	hold()
	if got, err := Read(p); err != nil || got.ComaPlan != "bbb" {
		t.Fatal("read:", got, err)
	}
	hold()
	if err := Remove(p); err != nil {
		t.Fatal("remove:", err)
	}
}

func TestConcurrentWritersNeverTearTheFile(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "state.json")
	if err := Write(p, sample()); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			for range 10 {
				if err := Write(p, sample()); err != nil {
					t.Error("write:", err)
				}
				if got, err := Read(p); err != nil || got.ComaPlan != "bbb" {
					t.Error("read:", got, err)
				}
			}
		})
	}
	wg.Wait()
	if entries, _ := os.ReadDir(dir); len(entries) != 1 {
		t.Errorf("temp files left behind: %v", entries)
	}
}

func TestRemoveSweepsOldTempFiles(t *testing.T) {
	p := filepath.Join(t.TempDir(), "state.json")
	old, fresh := p+".1.tmp", p+".2.tmp"
	for _, f := range []string{old, fresh} {
		if err := os.WriteFile(f, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chtimes(old, time.Time{}, time.Now().Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := Remove(p); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(old); !errors.Is(err, fs.ErrNotExist) {
		t.Error("old temp file kept")
	}
	if _, err := os.Stat(fresh); err != nil {
		t.Error("temp file of a live writer deleted")
	}
}

func BenchmarkWrite(b *testing.B) {
	p := filepath.Join(b.TempDir(), "state.json")
	f := sample()
	for i := range 100 {
		f.Frozen = append(f.Frozen, freeze.ProcID{PID: i, Created: 133_000_000_000_000_000, Name: "something.exe"})
	}
	for b.Loop() {
		if err := Write(p, f); err != nil {
			b.Fatal(err)
		}
	}
}
