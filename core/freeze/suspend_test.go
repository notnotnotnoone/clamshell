package freeze

import (
	"os/exec"
	"testing"
)

func TestSuspendResumeAndEcoQoSLabRat(t *testing.T) {
	cmd := exec.Command("notepad.exe")
	if err := cmd.Start(); err != nil {
		t.Fatalf("start lab-rat notepad.exe: %v", err)
	}
	defer func() {
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		_ = cmd.Wait()
	}()

	pid := cmd.Process.Pid

	if err := Suspend(pid); err != nil {
		t.Fatalf("Suspend(%d): %v", pid, err)
	}
	if err := Resume(pid); err != nil {
		t.Fatalf("Resume(%d): %v", pid, err)
	}
	if err := SetEcoQoS(pid, true); err != nil {
		t.Fatalf("SetEcoQoS(%d, true): %v", pid, err)
	}
	if err := SetEcoQoS(pid, false); err != nil {
		t.Fatalf("SetEcoQoS(%d, false): %v", pid, err)
	}
}
