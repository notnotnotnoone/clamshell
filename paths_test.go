package main

import (
	"path/filepath"
	"testing"
)

// `coma thaw` must find the session whatever folder and whichever copy of coma it runs from.
func TestDataDirIsAbsolute(t *testing.T) {
	t.Setenv("COMA_HOME", "")
	for _, p := range []string{statePath(), configPath(), logPath(), legacyStatePath()} {
		if !filepath.IsAbs(p) {
			t.Errorf("%q depends on the current folder", p)
		}
	}
	dir := t.TempDir()
	t.Setenv("COMA_HOME", dir)
	if filepath.Dir(statePath()) != dir {
		t.Errorf("COMA_HOME is ignored: %q", statePath())
	}
}
