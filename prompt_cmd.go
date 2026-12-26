package main

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sort"

	"clamshell/core/prompt"
)

func agentPaths(home, repo string) map[string]string {
	return map[string]string{
		"claude":      filepath.Join(home, ".claude", "CLAUDE.md"),
		"codex":       filepath.Join(home, ".codex", "AGENTS.md"),
		"opencode":    filepath.Join(home, ".config", "opencode", "AGENTS.md"),
		"project":     filepath.Join(repo, "AGENTS.md"),
		"antigravity": filepath.Join(home, ".gemini", "AGENTS.md"),
		"openclaw":    filepath.Join(home, ".openclaw", "workspace", "AGENTS.md"),
		"grok":        filepath.Join(home, ".grok", "AGENTS.md"),
		"copilot":     filepath.Join(home, ".copilot", "copilot-instructions.md"),
		"cline":       filepath.Join(home, "Documents", "Cline", "Rules", "coma.md"),
		"agents":      filepath.Join(home, ".agents", "AGENTS.md"),
		"roo":         filepath.Join(home, ".roo", "rules", "coma.md"),
		"continue":    filepath.Join(repo, ".continue", "rules", "coma.md"),
	}
}

// agentInUse reports whether "all" includes an agent: its folder exists, or for the project's own
// file, the current folder is in a git repo.
func agentInUse(agent, path string) bool {
	dir := filepath.Dir(path)
	switch agent {
	case "project":
		return inGitRepo(dir)
	case "cline", "continue", "openclaw", "roo": // these keep the file one folder deeper
		dir = filepath.Dir(dir)
	}
	st, err := os.Stat(dir)
	return err == nil && st.IsDir()
}

func inGitRepo(dir string) bool {
	for {
		if _, err := os.Stat(filepath.Join(dir, ".git")); err == nil {
			return true
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return false
		}
		dir = parent
	}
}

// refreshPrompts brings the blocks that are already installed up to date.
func refreshPrompts() error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	repo, err := os.Getwd()
	if err != nil {
		return err
	}
	_, err = prompt.RefreshInstalled(slices.Collect(maps.Values(agentPaths(home, repo)))...)
	return err
}

type promptListItem struct {
	Agent     string `json:"agent"`
	Path      string `json:"path"`
	Installed bool   `json:"installed"`
	Outdated  bool   `json:"outdated"`
}

func sortedAgentKeys(paths map[string]string) []string {
	keys := make([]string, 0, len(paths))
	for k := range paths {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func buildPromptList(paths map[string]string) []promptListItem {
	keys := sortedAgentKeys(paths)
	items := make([]promptListItem, 0, len(keys))
	for _, k := range keys {
		p := paths[k]
		items = append(items, promptListItem{
			Agent:     k,
			Path:      p,
			Installed: prompt.IsInstalled(p),
			Outdated:  prompt.Outdated(p),
		})
	}
	return items
}

func cmdInstallPrompt(args []string) int {
	home, _ := os.UserHomeDir()
	repo, _ := os.Getwd()
	return runInstallPrompt(args, agentPaths(home, repo))
}

func runInstallPrompt(args []string, paths map[string]string) int {
	keys := sortedAgentKeys(paths)
	if len(args) == 0 || args[0] == "--list" {
		b, err := json.MarshalIndent(buildPromptList(paths), "", "  ")
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		fmt.Println(string(b))
		return 0
	}
	if args[0] == "--agent" && len(args) > 1 {
		name := args[1]
		if name == "all-file-based" {
			ok, fail, skipped := 0, 0, 0
			for _, k := range keys {
				if !agentInUse(k, paths[k]) {
					skipped++
				} else if err := prompt.Install(paths[k]); err != nil {
					fmt.Fprintf(os.Stderr, "FAIL %s: %v (copy snippet manually)\n", k, err)
					fail++
				} else {
					ok++
				}
			}
			fmt.Printf("done ok=%d fail=%d skipped=%d (not used here)\n", ok, fail, skipped)
			if fail > 0 {
				return 1
			}
			return 0
		}
		p, ok := paths[name]
		if !ok {
			fmt.Fprintf(os.Stderr, "unknown agent %q\n", name)
			return 1
		}
		if err := prompt.Install(p); err != nil {
			fmt.Fprintf(os.Stderr, "FAIL: %v\nfixPrompt: append snippet to %s with %q block\n", err, p, prompt.Start)
			return 1
		}
		fmt.Printf("installed %s\n", p)
		return 0
	}
	if args[0] == "--uninstall" {
		for _, k := range keys {
			_ = prompt.Uninstall(paths[k])
		}
		fmt.Println("uninstalled (best effort)")
		return 0
	}
	fmt.Fprintln(os.Stderr, "usage: install-prompt --list | --agent <name|all-file-based> | --uninstall")
	return 1
}
