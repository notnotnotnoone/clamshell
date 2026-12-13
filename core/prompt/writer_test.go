package prompt

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInstallIdempotent(t *testing.T) {
	p := filepath.Join(t.TempDir(), "AGENTS.md")
	if err := Install(p); err != nil {
		t.Fatal(err)
	}
	if err := Install(p); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(p)
	if n := strings.Count(string(b), Start); n != 1 {
		t.Fatalf("want 1 block, got %d", n)
	}
}

func TestBackupAndUninstall(t *testing.T) {
	p := filepath.Join(t.TempDir(), "CLAUDE.md")
	os.WriteFile(p, []byte("hello"), 0600)
	if err := Install(p); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(p + ".bak"); err != nil {
		t.Fatal("want .bak")
	}
	if err := Uninstall(p); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(p)
	if strings.Contains(string(b), Start) {
		t.Fatal("want block removed")
	}
}

func TestInstallNestedDirAndIsInstalled(t *testing.T) {
	p := filepath.Join(t.TempDir(), ".claude", "nested", "CLAUDE.md")
	if IsInstalled(p) {
		t.Fatal("expected IsInstalled false before install")
	}
	if err := Install(p); err != nil {
		t.Fatalf("Install into nested dir failed: %v", err)
	}
	if !IsInstalled(p) {
		t.Fatal("expected IsInstalled true after install")
	}
	if err := Uninstall(p); err != nil {
		t.Fatalf("Uninstall failed: %v", err)
	}
	if IsInstalled(p) {
		t.Fatal("expected IsInstalled false after uninstall")
	}
}
