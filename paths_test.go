package main

import (
	"os"
	"path/filepath"
	"testing"
)

// `coma thaw` must find the state file whatever folder it is run from.
func TestStateAndConfigPathsSitBesideExe(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{statePath, configPath} {
		if !filepath.IsAbs(p) || filepath.Dir(p) != filepath.Dir(exe) {
			t.Fatalf("path %q is not beside the executable %q", p, exe)
		}
	}
}
