// Package autostart installs coma for the current user, starts its host at
// login without a window, and lets coma processes find and signal that host.
package autostart

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const (
	runValue = "Clamshell"
	// The leading "!" makes Windows delete the entry after the command ran
	// instead of before, so a thaw that is cut short gets another try.
	recoverValue = "!ClamshellRecover"

	// Windows ignores Run and RunOnce commands longer than this.
	maxRunCommand = 260
)

// system is every place this package writes to, so tests can point it elsewhere.
type system struct {
	run, runOnce, approved, env string // subkeys of HKCU
	dir                         string // install folder
	envChanged                  func()
}

func real() (*system, error) {
	local, err := windows.KnownFolderPath(windows.FOLDERID_LocalAppData, 0)
	if err != nil {
		return nil, fmt.Errorf("find local app data: %w", err)
	}
	const cv = `Software\Microsoft\Windows\CurrentVersion\`
	return &system{
		run:        cv + `Run`,
		runOnce:    cv + `RunOnce`,
		approved:   cv + `Explorer\StartupApproved\Run`,
		env:        `Environment`,
		dir:        filepath.Join(local, "Programs", "Clamshell"),
		envChanged: func() { broadcastSettingChange("Environment") },
	}, nil
}

// Enabled reports whether the host will really start at the next login: the
// entry exists, its program exists, and Task Manager has not disabled it.
func Enabled() bool {
	s, err := real()
	return err == nil && s.enabled()
}

// Enable starts `exe host --auto` at every login.
func Enable(exe string) error {
	s, err := real()
	if err != nil {
		return err
	}
	return s.enable(exe)
}

// Disable undoes Enable.
func Disable() error {
	s, err := real()
	if err != nil {
		return err
	}
	return s.disable()
}

// SetRecoverOnLogin schedules, or cancels, one `exe thaw` at the next login.
func SetRecoverOnLogin(exe string, on bool) error {
	s, err := real()
	if err != nil {
		return err
	}
	return s.setRecover(exe, on)
}

func (s *system) enabled() bool {
	cmd, err := readString(s.run, runValue)
	if err != nil {
		return false
	}
	exe, ok := hiddenExe(cmd)
	if !ok {
		return false
	}
	if st, err := os.Stat(exe); err != nil || st.IsDir() {
		return false
	}
	k, err := registry.OpenKey(registry.CURRENT_USER, s.approved, registry.QUERY_VALUE)
	if err != nil {
		return true
	}
	defer k.Close()
	// Undocumented but stable: an odd first byte means the user switched it off.
	flag, _, err := k.GetBinaryValue(runValue)
	return err != nil || len(flag) == 0 || flag[0]&1 == 0
}

func (s *system) enable(exe string) error {
	cmd, err := hiddenCommand(exe, "host", "--auto")
	if err != nil {
		return err
	}
	if err := writeString(s.run, runValue, cmd); err != nil {
		return fmt.Errorf("write startup entry: %w", err)
	}
	if err := deleteValue(s.approved, runValue); err != nil {
		return fmt.Errorf("clear the disabled flag: %w", err)
	}
	return nil
}

func (s *system) disable() error {
	return errors.Join(deleteValue(s.run, runValue), deleteValue(s.approved, runValue))
}

func (s *system) setRecover(exe string, on bool) error {
	if !on {
		return deleteValue(s.runOnce, recoverValue)
	}
	cmd, err := hiddenCommand(exe, "thaw")
	if err != nil {
		return err
	}
	return writeString(s.runOnce, recoverValue, cmd)
}

// hiddenCommand wraps a console program so that Explorer can start it at login
// without a console window: conhost gives it a console that is never shown.
func hiddenCommand(exe string, args ...string) (string, error) {
	exe, err := filepath.Abs(exe)
	if err != nil {
		return "", err
	}
	if _, err := os.Stat(exe); err != nil {
		return "", err
	}
	sys, err := windows.GetSystemDirectory()
	if err != nil {
		return "", err
	}
	cmd := `"` + filepath.Join(sys, "conhost.exe") + `" --headless "` + exe + `" ` + strings.Join(args, " ")
	if n := len(windows.StringToUTF16(cmd)) - 1; n > maxRunCommand {
		return "", fmt.Errorf("startup command is %d characters, Windows allows %d: %s", n, maxRunCommand, cmd)
	}
	return cmd, nil
}

// hiddenExe returns the program inside a hiddenCommand.
func hiddenExe(cmd string) (string, bool) {
	args, err := windows.DecomposeCommandLine(cmd)
	if err != nil || len(args) < 3 || args[1] != "--headless" {
		return "", false
	}
	return args[2], true
}

func readString(path, name string) (string, error) {
	k, err := registry.OpenKey(registry.CURRENT_USER, path, registry.QUERY_VALUE)
	if err != nil {
		return "", err
	}
	defer k.Close()
	v, _, err := k.GetStringValue(name)
	return v, err
}

func writeString(path, name, value string) error {
	k, _, err := registry.CreateKey(registry.CURRENT_USER, path, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	return k.SetStringValue(name, value)
}

func deleteValue(path, name string) error {
	k, err := registry.OpenKey(registry.CURRENT_USER, path, registry.SET_VALUE)
	if errors.Is(err, registry.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer k.Close()
	if err := k.DeleteValue(name); err != nil && !errors.Is(err, registry.ErrNotExist) {
		return err
	}
	return nil
}
