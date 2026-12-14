package main

import (
	"fmt"
	"os/exec"
	"strings"

	"golang.org/x/sys/windows"
)

// criticalSteps is the order tried at critical battery. Hibernation is often
// disabled (see `powercfg /a`), so it cannot be the only option.
func criticalSteps() []powerStep {
	return []powerStep{
		{"hibernate", runShut},
		{"sleep", suspend},
		// Modern Standby (S0) machines may refuse an explicit suspend; they
		// enter standby once the display is off.
		{"display off", displayOff},
	}
}

func runShut() error {
	out, err := exec.Command("shutdown", "/h").CombinedOutput()
	if err != nil {
		return fmt.Errorf("shutdown /h: %w: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

// enableShutdownPrivilege turns on SeShutdownPrivilege, which SetSuspendState
// requires and which is present but disabled in a normal process token.
func enableShutdownPrivilege() error {
	var token windows.Token
	if err := windows.OpenProcessToken(windows.CurrentProcess(), windows.TOKEN_ADJUST_PRIVILEGES|windows.TOKEN_QUERY, &token); err != nil {
		return err
	}
	defer token.Close()
	name, err := windows.UTF16PtrFromString("SeShutdownPrivilege")
	if err != nil {
		return err
	}
	tp := windows.Tokenprivileges{PrivilegeCount: 1}
	if err := windows.LookupPrivilegeValue(nil, name, &tp.Privileges[0].Luid); err != nil {
		return err
	}
	tp.Privileges[0].Attributes = windows.SE_PRIVILEGE_ENABLED
	return windows.AdjustTokenPrivileges(token, false, &tp, 0, nil, nil)
}

func suspend() error {
	if err := enableShutdownPrivilege(); err != nil {
		return fmt.Errorf("enable shutdown privilege: %w", err)
	}
	proc := windows.NewLazySystemDLL("powrprof.dll").NewProc("SetSuspendState")
	if err := proc.Find(); err != nil {
		return err
	}
	// hibernate=0, force=0, disableWakeEvents=0
	if r, _, err := proc.Call(0, 0, 0); r&0xff == 0 {
		return fmt.Errorf("SetSuspendState: %w", err)
	}
	return nil
}

func displayOff() error {
	const (
		hwndBroadcast  = 0xffff
		wmSysCommand   = 0x0112
		scMonitorPower = 0xF170
		monitorOff     = 2
	)
	proc := windows.NewLazySystemDLL("user32.dll").NewProc("PostMessageW")
	if err := proc.Find(); err != nil {
		return err
	}
	if r, _, err := proc.Call(hwndBroadcast, wmSysCommand, scMonitorPower, monitorOff); r == 0 {
		return fmt.Errorf("PostMessage SC_MONITORPOWER: %w", err)
	}
	return nil
}
