package proc

import "testing"

func TestProtectedRootsAndChildrenFrom(t *testing.T) {
	// Tree:
	// System(4) -> wininit(100) -> services(200) -> explorer(300) -> wt(400) -> pwsh(500) -> coma(600)
	//                                                           \-> chrome(700) -> chrome_renderer(701)
	//                                          pwsh(500) -> dev_node(800)
	//                                          coma(600) -> headless_chromium(900) -> gpu_proc(901)
	procs := []Info{
		{PID: 4, Name: "System", PPID: 0},
		{PID: 100, Name: "wininit.exe", PPID: 4},
		{PID: 200, Name: "services.exe", PPID: 100},
		{PID: 300, Name: "explorer.exe", PPID: 200},
		{PID: 400, Name: "wt.exe", PPID: 300},
		{PID: 500, Name: "pwsh.exe", PPID: 400},
		{PID: 600, Name: "coma.exe", PPID: 500},
		{PID: 700, Name: "chrome.exe", PPID: 300},
		{PID: 701, Name: "chrome.exe", PPID: 700},
		{PID: 800, Name: "node.exe", PPID: 500},
		{PID: 900, Name: "chromium.exe", PPID: 600},
		{PID: 901, Name: "chromium.exe", PPID: 900},
	}

	ancestors, childRoots := ProtectedRoots(procs, 600)

	// Ancestors should walk all the way to System(4).
	for _, pid := range []int{600, 500, 400, 300, 200, 100, 4} {
		if !ancestors[pid] {
			t.Errorf("expected PID %d in ancestors", pid)
		}
	}
	for _, pid := range []int{700, 701, 800, 900, 901} {
		if ancestors[pid] {
			t.Errorf("unexpected PID %d in ancestors", pid)
		}
	}

	// childRoots should ONLY include coma(600), pwsh(500), wt(400), stopping before explorer(300).
	for _, pid := range []int{600, 500, 400} {
		if !childRoots[pid] {
			t.Errorf("expected PID %d in childRoots", pid)
		}
	}
	for _, pid := range []int{300, 200, 100, 4} {
		if childRoots[pid] {
			t.Errorf("OS/shell-host PID %d must NOT be in childRoots", pid)
		}
	}

	children := ChildrenFrom(procs, childRoots)

	// chrome spawned by explorer must NOT be marked as a child.
	if children[700] || children[701] {
		t.Fatalf("explorer-spawned chrome (700/701) must NOT be in ChildrenFrom(procs, childRoots), got %v", children)
	}

	// Children spawned by pwsh or coma MUST be in ChildrenFrom(procs, childRoots).
	for _, pid := range []int{800, 900, 901} {
		if !children[pid] {
			t.Errorf("expected descendant PID %d in ChildrenFrom(procs, childRoots)", pid)
		}
	}
}

func TestProtectedRootsProtectsAgentRuntimeDescendants(t *testing.T) {
	// coma is launched from its own cmd sibling to Antigravity's app window.
	// Antigravity's helpers (language server, MCP servers) must be protected
	// descendants too, otherwise freezing them breaks the live agent.
	procs := []Info{
		{PID: 100, Name: "explorer.exe", PPID: 4},
		{PID: 200, Name: "cmd.exe", PPID: 100},
		{PID: 300, Name: "coma.exe", PPID: 200},
		{PID: 400, Name: "Antigravity.exe", PPID: 100},
		{PID: 401, Name: "language_server.exe", PPID: 400},
		{PID: 402, Name: "node.exe", PPID: 401},
		{PID: 403, Name: "python.exe", PPID: 401},
		{PID: 500, Name: "Discord.exe", PPID: 100},
	}
	_, childRoots := ProtectedRoots(procs, 300)
	kids := ChildrenFrom(procs, childRoots)

	for _, pid := range []int{401, 402, 403} {
		if !kids[pid] {
			t.Errorf("expected agent descendant PID %d to be protected", pid)
		}
	}
	if kids[400] {
		t.Error("agent runtime itself should be skipped by name, not marked IsChild")
	}
	if kids[500] {
		t.Error("unrelated sibling app (Discord) must not be protected")
	}
}

func TestProtectedRootsStopsBeforeAllOSHosts(t *testing.T) {
	hosts := []string{
		"explorer.exe", "wininit.exe", "services.exe", "svchost.exe",
		"userinit.exe", "csrss.exe", "smss.exe", "winlogon.exe", "System",
	}
	for _, host := range hosts {
		procs := []Info{
			{PID: 10, Name: host, PPID: 4},
			{PID: 20, Name: "coma.exe", PPID: 10},
			{PID: 30, Name: "discord.exe", PPID: 10},
			{PID: 40, Name: "node.exe", PPID: 20},
		}
		ancestors, childRoots := ProtectedRoots(procs, 20)
		if !ancestors[10] || !ancestors[20] {
			t.Fatalf("%s: expected 10 and 20 in ancestors, got %v", host, ancestors)
		}
		if childRoots[10] {
			t.Fatalf("%s: host PID 10 must not be in childRoots", host)
		}
		if !childRoots[20] {
			t.Fatalf("%s: self PID 20 must be in childRoots", host)
		}
		kids := ChildrenFrom(procs, childRoots)
		if kids[30] {
			t.Fatalf("%s: sibling discord (30) must not be in children", host)
		}
		if !kids[40] {
			t.Fatalf("%s: child node (40) must be in children", host)
		}
	}
}

func TestAncestorsAndChildrenFromEdgeCases(t *testing.T) {
	// Cycle in PPIDs should terminate safely without infinite loop.
	cyclic := []Info{
		{PID: 10, Name: "a.exe", PPID: 20},
		{PID: 20, Name: "b.exe", PPID: 10},
	}
	anc := AncestorsFrom(cyclic, 10)
	if !anc[10] || !anc[20] || len(anc) != 2 {
		t.Fatalf("unexpected cyclic ancestors: %v", anc)
	}

	// Missing selfPID still includes selfPID in ancestors and childRoots.
	ancEmpty, rootsEmpty := ProtectedRoots(nil, 1234)
	if !ancEmpty[1234] || !rootsEmpty[1234] {
		t.Fatalf("expected missing selfPID in ancestors and childRoots: %v %v", ancEmpty, rootsEmpty)
	}

	// Empty roots returns empty children.
	if got := ChildrenFrom(cyclic, nil); len(got) != 0 {
		t.Fatalf("expected empty children for nil roots, got %v", got)
	}
}

func TestReusedParentPIDIsNotAParent(t *testing.T) {
	procs := []Info{
		{PID: 10, Name: "claude.exe", Created: 500},
		{PID: 20, PPID: 10, Name: "old.exe", Created: 100},
		{PID: 30, PPID: 10, Name: "new.exe", Created: 600},
	}
	kids := ChildrenFrom(procs, map[int]bool{10: true})
	if kids[20] || !kids[30] {
		t.Fatalf("only the younger process is a child: %v", kids)
	}
	if anc := AncestorsFrom(procs, 20); anc[10] {
		t.Fatalf("a younger process cannot be an ancestor: %v", anc)
	}
}
