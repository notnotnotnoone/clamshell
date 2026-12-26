package autostart

import (
	"errors"
	"fmt"
	"path/filepath"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	errStillInJob = errors.New("the program is still in a job")

	procIsProcessInJob = windows.NewLazySystemDLL("kernel32.dll").NewProc("IsProcessInJob")
)

// SpawnHidden starts a program that no longer depends on the caller: it has its
// own invisible console, inherits no handles, ignores the caller's Ctrl+C and
// closing terminal, and runs in System32 so it keeps no folder busy.
//
// It also leaves the caller's job. If the job forbids that, Explorer stands in
// as the parent, whose job counts instead of ours. Only when that fails too does
// the program start inside the job and die with it.
func SpawnHidden(exe string, args ...string) (pid int, err error) {
	exe, err = filepath.Abs(exe)
	if err != nil {
		return 0, err
	}
	app, err := windows.UTF16PtrFromString(exe)
	if err != nil {
		return 0, err
	}
	sys, err := windows.GetSystemDirectory()
	if err != nil {
		return 0, err
	}
	cwd, err := windows.UTF16PtrFromString(sys)
	if err != nil {
		return 0, err
	}
	cmdline := windows.ComposeCommandLine(append([]string{exe}, args...))

	// A hidden console rather than none at all: with DETACHED_PROCESS every
	// console program the child starts would open a window of its own.
	const flags = windows.CREATE_NO_WINDOW | windows.CREATE_NEW_PROCESS_GROUP | windows.CREATE_DEFAULT_ERROR_MODE
	start := func(flags uint32, attrs *windows.ProcThreadAttributeList) (int, error) {
		cmd, err := windows.UTF16PtrFromString(cmdline) // CreateProcess may write to it
		if err != nil {
			return 0, err
		}
		env, err := windows.GetEnvironmentStrings() // ours, whoever the parent is
		if err != nil {
			return 0, err
		}
		defer windows.FreeEnvironmentStrings(env)
		si := windows.StartupInfoEx{ProcThreadAttributeList: attrs}
		si.Cb = uint32(unsafe.Sizeof(si))
		si.Flags, si.ShowWindow = windows.STARTF_USESHOWWINDOW, windows.SW_HIDE
		flags |= windows.EXTENDED_STARTUPINFO_PRESENT | windows.CREATE_UNICODE_ENVIRONMENT
		var pi windows.ProcessInformation
		if err := windows.CreateProcess(app, cmd, nil, nil, false, flags, env, cwd, &si.StartupInfo, &pi); err != nil {
			return 0, err
		}
		defer windows.CloseHandle(pi.Process)
		defer windows.CloseHandle(pi.Thread)
		if flags&windows.CREATE_SUSPENDED != 0 {
			// Jobs can be nested, and breaking away may only leave the inner ones.
			if inJob(pi.Process) {
				_ = windows.TerminateProcess(pi.Process, 1)
				return 0, errStillInJob
			}
			if _, err := windows.ResumeThread(pi.Thread); err != nil {
				_ = windows.TerminateProcess(pi.Process, 1)
				return 0, err
			}
		}
		return int(pi.ProcessId), nil
	}
	pid, err = start(flags|windows.CREATE_BREAKAWAY_FROM_JOB|windows.CREATE_SUSPENDED, nil)
	if !errors.Is(err, windows.ERROR_ACCESS_DENIED) && !errors.Is(err, errStillInJob) {
		return pid, err
	}
	err = withShellAsParent(func(attrs *windows.ProcThreadAttributeList) (err error) {
		pid, err = start(flags, attrs)
		return err
	})
	if err != nil {
		pid, err = start(flags, nil)
	}
	return pid, err
}

func inJob(process windows.Handle) bool {
	var in int32
	r, _, _ := procIsProcessInJob.Call(uintptr(process), 0, uintptr(unsafe.Pointer(&in)))
	return r != 0 && in != 0
}

// withShellAsParent runs start with attributes that make Explorer the parent.
func withShellAsParent(start func(*windows.ProcThreadAttributeList) error) error {
	var pid uint32
	_, _ = windows.GetWindowThreadProcessId(windows.GetShellWindow(), &pid)
	if pid == 0 {
		return errors.New("Explorer is not running")
	}
	parent, err := windows.OpenProcess(windows.PROCESS_CREATE_PROCESS, false, pid)
	if err != nil {
		return fmt.Errorf("open Explorer: %w", err)
	}
	defer windows.CloseHandle(parent)
	attrs, err := windows.NewProcThreadAttributeList(1)
	if err != nil {
		return err
	}
	defer attrs.Delete()
	if err := attrs.Update(windows.PROC_THREAD_ATTRIBUTE_PARENT_PROCESS, unsafe.Pointer(&parent), unsafe.Sizeof(parent)); err != nil {
		return err
	}
	return start(attrs.List())
}
