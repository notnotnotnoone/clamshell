package autostart

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// TestLoginCommandShowsNoWindow runs the exact Run entry the way Explorer does.
func TestLoginCommandShowsNoWindow(t *testing.T) {
	h := newHelper(t, "host")
	cmd, err := hiddenCommand(h.exe, "host", "--auto")
	must(t, err)
	end := strings.Index(cmd[1:], `"`) + 2
	verb, file, args := windows.StringToUTF16Ptr("open"), windows.StringToUTF16Ptr(cmd[1:end-1]), windows.StringToUTF16Ptr(cmd[end+1:])

	finish := h.watchWindows()
	must(t, windows.ShellExecute(0, verb, file, args, nil, windows.SW_SHOWNORMAL))
	r := h.read("host")
	time.Sleep(500 * time.Millisecond)
	if w := finish(r.PID, r.PPID); len(w) != 0 {
		t.Errorf("a window appeared: %v", w)
	}
	if !reflect.DeepEqual(r.Args, []string{"host", "--auto"}) {
		t.Errorf("args = %q", r.Args)
	}
	if !r.HasConsole || r.WindowVisible || r.StdoutErr != "" {
		t.Errorf("want a working, invisible console: %+v", r)
	}
	h.stop("host", r.PID)
	eventually(t, "conhost to exit", func() bool { return !running(r.PPID) })
}

// TestSpawnHiddenOutlivesItsTerminal starts a launcher in its own console and
// in a job that kills its members, as terminals and agents do, then takes both
// away.
func TestSpawnHiddenOutlivesItsTerminal(t *testing.T) {
	h := newHelper(t, "launcher")
	job, err := windows.CreateJobObject(nil, nil)
	must(t, err)
	info := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
	info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE | windows.JOB_OBJECT_LIMIT_BREAKAWAY_OK
	_, err = windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info)))
	must(t, err)

	finish := h.watchWindows()
	launcher := startSuspended(t, h.exe, windows.CREATE_NEW_CONSOLE)
	must(t, windows.AssignProcessToJobObject(job, launcher.Process))
	_, err = windows.ResumeThread(launcher.Thread)
	must(t, err)

	l := h.read("launcher")
	r := h.read("host")
	if r.PID != l.ChildPID { // the parent may be Explorer, see SpawnHidden
		t.Fatalf("launcher %+v, child %+v", l, r)
	}
	if !reflect.DeepEqual(r.Args, []string{"host", "--once", `a "b" c\`}) {
		t.Errorf("args = %q", r.Args)
	}
	if !r.HasConsole || r.WindowVisible || r.StdoutErr != "" {
		t.Errorf("want a working, invisible console: %+v", r)
	}
	if sys, _ := windows.GetSystemDirectory(); !strings.EqualFold(r.Cwd, sys) {
		t.Errorf("cwd = %s", r.Cwd)
	}

	// Close the terminal window, then whatever is left of the job.
	const wmClose = 0x10
	_, _, _ = windows.NewLazySystemDLL("user32.dll").NewProc("PostMessageW").Call(l.ConsoleHwnd, wmClose, 0, 0)
	eventually(t, "launcher to die with its console", func() bool { return !running(l.PID) })
	must(t, windows.CloseHandle(job))
	time.Sleep(500 * time.Millisecond)
	if !running(r.PID) {
		t.Fatal("the child died with its launcher")
	}
	if err := os.Remove(filepath.Join(h.dir, "leak.txt")); err != nil {
		t.Errorf("the child inherited a handle: %v", err)
	}
	if w := finish(r.PID, l.PID); len(w) != 0 {
		t.Errorf("a window appeared: %v", w)
	}
	h.stop("host", r.PID)
}

// A job that forbids leaving must not stop the program from starting.
func TestSpawnHiddenInAStrictJob(t *testing.T) {
	h := newHelper(t, "launcher")
	job, err := windows.CreateJobObject(nil, nil)
	must(t, err)
	defer windows.CloseHandle(job)
	launcher := startSuspended(t, h.exe, windows.CREATE_NO_WINDOW)
	must(t, windows.AssignProcessToJobObject(job, launcher.Process))
	_, err = windows.ResumeThread(launcher.Thread)
	must(t, err)
	l, r := h.read("launcher"), h.read("host")
	h.stop("host", r.PID)
	h.stop("launcher", l.PID)
}

func TestSpawnHiddenReportsMissingProgram(t *testing.T) {
	if pid, err := SpawnHidden(filepath.Join(t.TempDir(), "nope.exe")); err == nil || pid != 0 {
		t.Fatalf("pid=%d err=%v", pid, err)
	}
}

func startSuspended(t *testing.T, exe string, flags uint32) windows.ProcessInformation {
	t.Helper()
	si := windows.StartupInfo{Flags: windows.STARTF_USESHOWWINDOW, ShowWindow: windows.SW_HIDE}
	si.Cb = uint32(unsafe.Sizeof(si))
	var pi windows.ProcessInformation
	must(t, windows.CreateProcess(windows.StringToUTF16Ptr(exe), windows.StringToUTF16Ptr(`"`+exe+`"`), nil, nil, false,
		flags|windows.CREATE_SUSPENDED, nil, nil, &si, &pi))
	t.Cleanup(func() {
		_ = windows.TerminateProcess(pi.Process, 1)
		_ = windows.CloseHandle(pi.Process)
		_ = windows.CloseHandle(pi.Thread)
	})
	return pi
}
