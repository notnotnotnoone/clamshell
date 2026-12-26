package autostart

import (
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// killJob makes a job that kills its members when its handle closes.
func killJob(t *testing.T, extra uint32) windows.Handle {
	t.Helper()
	job, err := windows.CreateJobObject(nil, nil)
	must(t, err)
	info := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
	info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE | extra
	// Not windows.SetInformationJobObject: it takes a uintptr, which does not keep info in place.
	r, _, err := windows.NewLazySystemDLL("kernel32.dll").NewProc("SetInformationJobObject").Call(
		uintptr(job), windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&info)), unsafe.Sizeof(info))
	if r == 0 {
		t.Fatal(err)
	}
	return job
}

// The launcher sits in a job it may not leave. The child must survive that job,
// or a laptop in Coma would have nobody left to thaw it.
func TestSpawnHiddenOutlivesAStrictJob(t *testing.T) {
	for name, limits := range map[string][]uint32{
		"strict": {0},
		// Breaking away succeeds here, but only out of the inner job.
		"strict around a loose one": {0, windows.JOB_OBJECT_LIMIT_BREAKAWAY_OK},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHelper(t, "launcher")
			finish := h.watchWindows()
			launcher := startSuspended(t, h.exe, windows.CREATE_NO_WINDOW)
			var jobs []windows.Handle
			for _, extra := range limits {
				job := killJob(t, extra)
				jobs = append(jobs, job)
				must(t, windows.AssignProcessToJobObject(job, launcher.Process))
			}
			_, err := windows.ResumeThread(launcher.Thread)
			must(t, err)

			// The report also proves the environment: without the launcher's own
			// variables the child would not know its role or folder.
			l, r := h.read("launcher"), h.read("host")
			if r.PID != l.ChildPID {
				t.Errorf("launcher %+v, child %+v", l, r)
			}
			if !r.HasConsole || r.WindowVisible || r.StdoutErr != "" {
				t.Errorf("want a working, invisible console: %+v", r)
			}
			for _, job := range jobs {
				must(t, windows.CloseHandle(job))
			}
			eventually(t, "launcher to die with its job", func() bool { return !running(l.PID) })
			time.Sleep(500 * time.Millisecond)
			if !running(r.PID) {
				t.Error("the child died with the job")
			}
			if w := finish(r.PID, l.PID); len(w) != 0 {
				t.Errorf("a window appeared: %v", w)
			}
			h.stop("host", r.PID)
		})
	}
}
