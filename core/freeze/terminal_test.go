package freeze

import "testing"

// Terminals started by the default-terminal handoff are not descendants of the
// shell, so lineage alone does not protect them. Freezing one hangs its window.
func TestTerminalHostsNeverFrozen(t *testing.T) {
	for _, name := range []string{"OpenConsole.exe", "WindowsTerminal.exe"} {
		p := Proc{PID: 100, Name: name, ExePath: `C:\Program Files\WindowsApps\Terminal\` + name}
		if d, why := Decide(p, false); d != Skip {
			t.Fatalf("%s: want skip, got %s (%s)", name, d, why)
		}
	}
}
