package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"clamshell/core/auto"
	"clamshell/core/autostart"
	"clamshell/core/freeze"
	"clamshell/core/power"
	"clamshell/core/proc"
	"clamshell/core/session"
)

// The end-to-end test runs this test binary as coma.exe: real processes, signals, guard and lid
// watcher, but a pretend machine that lives in a JSON file.

func TestMain(m *testing.M) {
	if ns := os.Getenv("COMA_E2E"); ns != "" {
		usePretendMachine(ns)
		os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
	}
	os.Exit(m.Run())
}

const pretendPlan = "381b4222-f694-41f0-9685-ff5bb260df2e"

type pretend struct {
	Plans  map[string]string // GUID to name
	Active string
	Frozen []int
	Clones int
	Lid    uint32
}

func pretendPath() string { return dataPath("machine.json") }

func loadPretend() (m pretend) {
	for range 100 {
		if b, err := os.ReadFile(pretendPath()); err == nil && json.Unmarshal(b, &m) == nil {
			return m
		}
		time.Sleep(5 * time.Millisecond)
	}
	panic("no machine.json")
}

var pretendLock = func(func()) {}

func change(f func(m *pretend)) {
	pretendLock(func() {
		m := loadPretend()
		f(&m)
		b, _ := json.Marshal(m)
		var err error
		for range 100 {
			if err = writeFile(pretendPath(), b); err == nil {
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
		panic(err)
	})
}

type pretendPower struct{}

func (pretendPower) List() (out []power.Plan, err error) {
	m := loadPretend()
	for id, name := range m.Plans {
		out = append(out, power.Plan{GUID: id, Name: name, Active: id == m.Active})
	}
	return out, nil
}
func (pretendPower) ActiveGUID() (string, error) { return loadPretend().Active, nil }
func (pretendPower) Clone(_, name string) (id string, err error) {
	change(func(m *pretend) {
		m.Clones++
		id = fmt.Sprintf("c0c0c0c0-0000-0000-0000-%012d", m.Clones)
		m.Plans[id] = name
	})
	return id, nil
}
func (pretendPower) Activate(id string) error {
	change(func(m *pretend) { m.Active = id })
	return nil
}
func (pretendPower) Delete(id string) error {
	change(func(m *pretend) { delete(m.Plans, id) })
	return nil
}
func (pretendPower) TuneComa(string, int) error  { return nil }
func (pretendPower) SetCPUMax(string, int) error { return nil }
func (pretendPower) Heal(string) (bool, error) {
	change(func(m *pretend) {
		if m.Plans[m.Active] == power.ComaName {
			m.Active = pretendPlan
		}
		for id, name := range m.Plans {
			if name == power.ComaName {
				delete(m.Plans, id)
			}
		}
	})
	return true, nil
}
func (pretendPower) Lookup(id string) (bool, bool, error) {
	name, ok := loadPretend().Plans[id]
	return ok, name == power.ComaName, nil
}
func (pretendPower) LidAction(string) (uint32, uint32, error) { return 0, loadPretend().Lid, nil }
func (pretendPower) SetLidAction(_ string, _, dc uint32) error {
	change(func(m *pretend) { m.Lid = dc })
	return nil
}

type pretendFreezer struct{}

func (pretendFreezer) Suspend(id freeze.ProcID) error {
	time.Sleep(10 * time.Millisecond) // long enough to be killed in the middle
	change(func(m *pretend) { m.Frozen = append(m.Frozen, id.PID) })
	return nil
}
func (pretendFreezer) Resume(id freeze.ProcID) error {
	change(func(m *pretend) {
		m.Frozen = slices.DeleteFunc(m.Frozen, func(pid int) bool { return pid == id.PID })
	})
	return nil
}
func (pretendFreezer) Capture(id freeze.ProcID) (freeze.Throttled, error) {
	return freeze.Throttled{ProcID: id}, nil
}
func (pretendFreezer) ApplyThrottle(freeze.Throttled) error { return nil }
func (pretendFreezer) Unthrottle(freeze.Throttled) error    { return nil }
func (pretendFreezer) Alive(id freeze.ProcID) bool {
	return id.PID >= 1_000_000 || freeze.Alive(id) // pretend apps, or a real host
}

func usePretendMachine(ns string) {
	autostart.UseNamespace(ns)
	lock := session.NamedLock(`Local\ClamshellTest.Machine.` + ns)
	pretendLock = func(f func()) {
		release, err := lock(10 * time.Second)
		if err != nil {
			panic(err)
		}
		defer release()
		f()
	}
	newEngine = func(path string) *session.Engine {
		e := session.New(path, proc.Rules{})
		e.Power, e.Freezer = pretendPower{}, pretendFreezer{}
		e.Lock = session.NamedLock(`Local\ClamshellTest.State.` + ns)
		e.Classify = func() (out []proc.Verdict, err error) {
			for i := range 40 {
				out = append(out, proc.Verdict{Info: proc.Info{PID: 1_000_000 + i, Name: "app.exe", Created: 1}, Decision: freeze.Freeze})
			}
			return out, nil
		}
		return e
	}
	newArmer = func() *auto.Armer {
		return &auto.Armer{Path: dataPath("armed.json"), Power: pretendPower{}, Lock: session.NamedLock(`Local\ClamshellTest.Armed.` + ns)}
	}
	requestLock = session.NamedLock(`Local\ClamshellTest.Request.` + ns)
	autoEnabled = func() bool { _, err := os.Stat(dataPath("auto")); return err == nil }
	setRecoverOnLogin = func(string, bool) error { return nil }
	powerDownNow = func(critical bool, _ uint32) { logf("PRETEND SLEEP critical=%v", critical) }
}

type rig struct {
	t   *testing.T
	dir string
	ns  string
}

func newRig(t *testing.T) *rig {
	if testing.Short() {
		t.Skip("starts real processes")
	}
	r := &rig{t: t, dir: t.TempDir(), ns: fmt.Sprintf("%d-%d", os.Getpid(), time.Now().UnixNano())}
	b, _ := json.Marshal(pretend{Plans: map[string]string{pretendPlan: "Balanced"}, Active: pretendPlan, Lid: 1})
	if err := os.WriteFile(filepath.Join(r.dir, "machine.json"), b, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("COMA_HOME", r.dir)
	t.Setenv("COMA_E2E", r.ns)
	autostart.UseNamespace(r.ns)
	t.Cleanup(func() {
		_ = os.Remove(filepath.Join(r.dir, "auto"))
		if err := autostart.Signal(sigStop); err == nil {
			r.until("host is gone", func() bool { return !autostart.HostRunning() })
		}
		time.Sleep(500 * time.Millisecond) // the guard leaves right after
		if t.Failed() {
			log, _ := os.ReadFile(filepath.Join(r.dir, "host.log"))
			t.Logf("host.log:\n%s", log)
		}
	})
	return r
}

func (r *rig) coma(args ...string) (string, error) {
	out, err := exec.Command(os.Args[0], args...).CombinedOutput()
	return string(out), err
}

func (r *rig) must(args ...string) string {
	r.t.Helper()
	out, err := r.coma(args...)
	if err != nil {
		r.t.Fatalf("coma %v: %v\n%s", args, err, out)
	}
	return out
}

func (r *rig) until(what string, ok func() bool) {
	r.t.Helper()
	for start := time.Now(); time.Since(start) < 20*time.Second; time.Sleep(25 * time.Millisecond) {
		if ok() {
			return
		}
	}
	r.t.Errorf("never happened: %s (machine %+v)", what, loadPretend())
}

func (r *rig) isNormal() bool {
	m := loadPretend()
	_, err := os.Stat(statePath())
	return m.Active == pretendPlan && len(m.Plans) == 1 && len(m.Frozen) == 0 && m.Lid == 1 && errors.Is(err, os.ErrNotExist)
}

func (r *rig) killHost() {
	r.t.Helper()
	var id freeze.ProcID
	r.until("host wrote its id", func() bool {
		b, err := os.ReadFile(hostIDPath())
		return err == nil && json.Unmarshal(b, &id) == nil
	})
	p, err := os.FindProcess(id.PID)
	if err != nil {
		r.t.Fatal(err)
	}
	if err := p.Kill(); err != nil {
		r.t.Fatal(err)
	}
}

func TestE2EEnterStatusThaw(t *testing.T) {
	r := newRig(t)
	for range 3 {
		r.must("enter", "--live", "--offline")
		if s := r.must("check"); !strings.Contains(s, `"mode": "coma"`) || !strings.Contains(s, `"frozen": 40`) {
			t.Fatalf("status in Coma: %s", s)
		}
		r.must("enter") // already on: fine
		r.must("thaw")
		if !r.isNormal() {
			t.Fatalf("after thaw: %+v", loadPretend())
		}
		if s := r.must("check"); !strings.Contains(s, `"mode": "normal"`) {
			t.Fatalf("status after thaw: %s", s)
		}
	}
	r.must("thaw") // nothing to do
}

func TestE2EHostKilledInComa(t *testing.T) {
	r := newRig(t)
	r.must("enter", "--offline")
	r.killHost()
	r.until("the guard cleaned up", r.isNormal)
	r.must("enter", "--offline") // and nothing blocks the next one
	r.must("thaw")
}

func TestE2EHostKilledWhileFreezing(t *testing.T) {
	r := newRig(t)
	entered := make(chan struct{})
	go func() { _, _ = r.coma("enter", "--offline"); close(entered) }()
	r.until("some apps are frozen", func() bool { n := len(loadPretend().Frozen); return n > 3 && n < 40 })
	r.killHost()
	<-entered // it may have started a second host, which is what the user asked for
	r.must("thaw")
	r.until("everything is back", r.isNormal)
}

func TestE2EThawWhileFreezing(t *testing.T) {
	r := newRig(t)
	entered := make(chan struct{})
	go func() { _, _ = r.coma("enter", "--offline"); close(entered) }()
	r.until("some apps are frozen", func() bool { n := len(loadPretend().Frozen); return n > 3 && n < 40 })
	r.must("thaw")
	<-entered
	r.until("everything is back", r.isNormal)
}

// The recorded five-day bug: the laptop starts on a leftover Coma plan.
func TestE2EStuckOnOldComaPlan(t *testing.T) {
	r := newRig(t)
	stick := func() {
		change(func(m *pretend) { m.Plans["7678830a"] = power.ComaName; m.Active = "7678830a" })
	}
	pretendLock = func(f func()) { f() }
	stick()
	r.must("thaw")
	if !r.isNormal() {
		t.Fatalf("thaw did not repair it: %+v", loadPretend())
	}
	stick()
	r.must("enter", "--offline")
	r.must("thaw")
	if !r.isNormal() {
		t.Fatalf("enter and thaw did not repair it: %+v", loadPretend())
	}
}

func TestE2EAutoOff(t *testing.T) {
	r := newRig(t)
	r.auto()
	r.must("enter", "--offline") // the resident host serves this too
	r.must("thaw")
	if !autostart.HostRunning() {
		t.Fatal("the resident host must stay after a thaw")
	}
	_ = os.Remove(dataPath("auto"))
	_ = autostart.Signal(sigReload)
	r.until("host left", func() bool { return !autostart.HostRunning() })
	r.until("lid action is given back", r.isNormal)
}

func (r *rig) auto() {
	r.t.Helper()
	if err := os.WriteFile(dataPath("auto"), nil, 0o600); err != nil {
		r.t.Fatal(err)
	}
	if err := spawnHost(); err != nil {
		r.t.Fatal(err)
	}
	r.until("host runs", autostart.HostRunning)
}

// staysNormal gives a late enter time to show up.
func (r *rig) staysNormal() {
	r.t.Helper()
	r.until("everything is back", r.isNormal)
	time.Sleep(3 * time.Second)
	if !r.isNormal() {
		r.t.Errorf("Coma came back after a thaw: %+v", loadPretend())
	}
}

// A thaw at any moment of an enter wins, also while the host is still starting.
func TestE2EThawAnyMoment(t *testing.T) {
	for _, delay := range []time.Duration{0, 20, 50, 90, 140, 250, 600} {
		r := newRig(t)
		usePretendMachine(r.ns)
		entered := make(chan string, 1)
		go func() { out, _ := r.coma("enter", "--offline"); entered <- out }()
		r.until("asked", func() bool { _, ok := readRequest(); return ok || autostart.HostRunning() })
		time.Sleep(delay * time.Millisecond)
		if _, err := requestThaw(); err != nil {
			t.Errorf("thaw after %dms: %v", delay, err)
		}
		if out := <-entered; !strings.Contains(out, "cancelled by a thaw") && !strings.Contains(out, "Coma is on") {
			t.Errorf("enter said %q", out)
		}
		r.staysNormal()
	}
}

func TestE2EAnswerCannotBeWritten(t *testing.T) {
	r := newRig(t)
	r.auto()
	if err := os.MkdirAll(filepath.Join(enterResultPath(), "x"), 0o755); err != nil {
		t.Fatal(err)
	}
	r.must("enter", "--offline")
	r.must("thaw")
	if !autostart.HostRunning() {
		t.Error("Auto is on and nobody listens")
	}
}

func TestE2EStateFileLockedDuringThaw(t *testing.T) {
	r := newRig(t)
	r.auto()
	r.must("enter", "--offline")
	p, _ := windows.UTF16PtrFromString(statePath())
	h, err := windows.CreateFile(p, windows.GENERIC_READ, windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := autostart.Signal(sigThaw); err != nil { // like opening the lid
		t.Fatal(err)
	}
	r.until("apps are back", func() bool { return len(loadPretend().Frozen) == 0 })
	time.Sleep(3 * time.Second)
	_ = windows.CloseHandle(h)
	r.until("the record is gone too", func() bool { m := r.must("check"); return strings.Contains(m, `"mode": "normal"`) })
	r.must("enter", "--offline")
	r.must("thaw")
}

func TestE2EDeadHelperIsRevived(t *testing.T) {
	r := newRig(t)
	r.auto()
	r.killHost()
	r.until("host is gone", func() bool { return !autostart.HostRunning() })
	r.must("check")
	r.until("host runs again", autostart.HostRunning)
}

// An agent's tool may run coma in a job that ends with the tool. The host must not.
func TestE2EEnterInsideAJobThatIsKilled(t *testing.T) {
	r := newRig(t)
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	info := &windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
	info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, err := windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(info)), uint32(unsafe.Sizeof(*info))); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(os.Args[0], "enter", "--offline")
	cmd.SysProcAttr = &windows.SysProcAttr{CreationFlags: windows.CREATE_SUSPENDED}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	p, err := windows.OpenProcess(windows.PROCESS_ALL_ACCESS, false, uint32(cmd.Process.Pid))
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(p)
	if err := windows.AssignProcessToJobObject(job, p); err != nil {
		t.Fatal(err)
	}
	_, _, _ = windows.NewLazySystemDLL("ntdll.dll").NewProc("NtResumeProcess").Call(uintptr(p))
	if err := cmd.Wait(); err != nil {
		t.Fatal(err)
	}
	_ = windows.CloseHandle(job)
	time.Sleep(time.Second)
	if !autostart.HostRunning() {
		t.Error("the host died with the tool that started it")
	}
	r.must("thaw")
	r.until("everything is back", r.isNormal)
}
