package main

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"clamshell/core/prompt"
)

const oldBlock = prompt.Start + "\nold text\n" + prompt.End + "\n"

func putFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestPromptListReportsOutdated(t *testing.T) {
	dir := t.TempDir()
	paths := map[string]string{"a": filepath.Join(dir, "a.md"), "b": filepath.Join(dir, "b.md")}
	putFile(t, paths["a"], "mine\n\n"+oldBlock)
	list := buildPromptList(paths)
	if !list[0].Installed || !list[0].Outdated || list[1].Outdated {
		t.Fatalf("%+v", list)
	}
	if rc := runInstallPrompt([]string{"--agent", "a"}, paths); rc != 0 {
		t.Fatal("install failed")
	}
	if list = buildPromptList(paths); !list[0].Installed || list[0].Outdated {
		t.Fatalf("%+v", list)
	}
}

func TestInstallAllSkipsUnusedAgents(t *testing.T) {
	home, repo := t.TempDir(), filepath.Join(t.TempDir(), "sub", "folder")
	for _, dir := range []string{
		filepath.Join(home, ".claude"), filepath.Join(home, ".roo"), filepath.Join(home, ".config"),
		filepath.Join(home, "Documents"), repo,
	} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	paths := agentPaths(home, repo)
	installed := func() (out []string) {
		for _, it := range buildPromptList(paths) {
			if it.Installed {
				out = append(out, it.Agent)
			}
		}
		return out
	}
	all := []string{"--agent", "all-file-based"}
	if rc := runInstallPrompt(all, paths); rc != 0 || !slices.Equal(installed(), []string{"claude", "roo"}) {
		t.Fatalf("exit code %d, installed %v", rc, installed())
	}
	if _, err := os.Stat(filepath.Join(home, ".codex")); err == nil {
		t.Fatal("created a folder for an agent that is not here")
	}

	putFile(t, filepath.Join(filepath.Dir(repo), ".git"), "gitdir: elsewhere") // a worktree has a file
	if rc := runInstallPrompt(all, paths); rc != 0 || !slices.Contains(installed(), "project") {
		t.Fatalf("exit code %d, installed %v", rc, installed())
	}
	// Asking for one agent by name still works.
	if rc := runInstallPrompt([]string{"--agent", "codex"}, paths); rc != 0 || !slices.Contains(installed(), "codex") {
		t.Fatalf("exit code %d, installed %v", rc, installed())
	}
}

func TestInstallAllFromTheApp(t *testing.T) {
	home := t.TempDir()
	t.Setenv("USERPROFILE", home)
	t.Chdir(t.TempDir())
	putFile(t, filepath.Join(home, ".claude", "CLAUDE.md"), "mine\n\n"+oldBlock)

	var b prodTUIBackend
	i := slices.IndexFunc(b.ListPrompts(), func(it tuiPrompt) bool { return it.Agent == "claude" })
	if !b.ListPrompts()[i].Outdated {
		t.Fatal("not shown as outdated")
	}
	items, err := b.InstallAllPrompts()
	if err != nil || len(items) != 1 || items[0].Agent != "claude" || b.ListPrompts()[i].Outdated {
		t.Fatalf("%+v %v", items, err)
	}
}
