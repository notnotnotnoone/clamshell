package autostart

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// The test binary doubles as the program being launched: copied to a temp
// folder and started with helperEnv set, it plays one of the roles below.
const (
	helperEnv = "CLAMSHELL_TEST_HELPER"
	dirEnv    = "CLAMSHELL_TEST_DIR"
	prefixEnv = "CLAMSHELL_TEST_PREFIX"
)

type report struct {
	PID, PPID     int
	Args          []string
	Cwd           string
	HasConsole    bool
	WindowVisible bool
	StdoutErr     string
	ConsoleHwnd   uintptr
	ChildPID      int
	Err           string
}

var procGetConsoleWindow = windows.NewLazySystemDLL("kernel32.dll").NewProc("GetConsoleWindow")

func TestMain(m *testing.M) {
	role := os.Getenv(helperEnv)
	if role == "" {
		os.Exit(m.Run())
	}
	dir := os.Getenv(dirEnv)
	ipcPrefix = os.Getenv(prefixEnv)
	r := report{PID: os.Getpid(), PPID: os.Getppid(), Args: os.Args[1:]}
	r.Cwd, _ = os.Getwd()
	h, _, _ := procGetConsoleWindow.Call()
	r.ConsoleHwnd = h
	// GetConsoleWindow is 0 for a console without a window, so ask the console itself.
	if con, err := os.OpenFile("CONOUT$", os.O_RDWR, 0); err == nil {
		var mode uint32
		r.HasConsole = windows.GetConsoleMode(windows.Handle(con.Fd()), &mode) == nil
		con.Close()
	}
	r.WindowVisible = h != 0 && windows.IsWindowVisible(windows.HWND(h))

	switch role {
	case "host":
		// More than a pipe buffer, to prove nobody has to read it.
		if _, err := fmt.Print(strings.Repeat("0123456789abcdef\n", 20000)); err != nil {
			r.StdoutErr = err.Error()
		}
	case "launcher":
		// Leave an inheritable handle around; the child must not get it.
		p, _ := windows.UTF16PtrFromString(filepath.Join(dir, "leak.txt"))
		sa := &windows.SecurityAttributes{InheritHandle: 1}
		sa.Length = uint32(unsafe.Sizeof(*sa))
		if _, err := windows.CreateFile(p, windows.GENERIC_WRITE, 0, sa, windows.CREATE_ALWAYS, 0, 0); err != nil {
			r.Err = err.Error()
		}
		os.Setenv(helperEnv, "host")
		pid, err := SpawnHidden(os.Args[0], "host", "--once", `a "b" c\`)
		r.ChildPID = pid
		if err != nil {
			r.Err = err.Error()
		}
	case "lock":
		_, ok, err := AcquireHost()
		if !ok || err != nil {
			r.Err = fmt.Sprint(ok, err)
		}
	case "listen":
		ch, _, err := Listen("Thaw")
		if err != nil {
			r.Err = err.Error()
		}
		go func() {
			<-ch
			_ = os.WriteFile(filepath.Join(dir, "thawed"), nil, 0o644)
		}()
	}
	b, _ := json.Marshal(r)
	tmp := filepath.Join(dir, role+".tmp")
	_ = os.WriteFile(tmp, b, 0o644)
	_ = os.Rename(tmp, filepath.Join(dir, role+".json"))
	for i := 0; i < 1200; i++ { // never outlive a broken test for long
		if _, err := os.Stat(filepath.Join(dir, "stop-"+role)); err == nil {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	os.Exit(0)
}

type helper struct {
	t   *testing.T
	exe string
	dir string
}

func newHelper(t *testing.T, role string) helper {
	t.Helper()
	self, err := os.Executable()
	must(t, err)
	b, err := os.ReadFile(self)
	must(t, err)
	base := filepath.Join(t.TempDir(), "with space & ünï")
	must(t, os.MkdirAll(base, 0o755))
	h := helper{t: t, dir: base, exe: filepath.Join(base, fmt.Sprintf("comahelper%d.exe", time.Now().UnixNano()))}
	must(t, os.WriteFile(h.exe, b, 0o755))
	testPrefix(t)
	t.Setenv(helperEnv, role)
	t.Setenv(dirEnv, base)
	t.Setenv(prefixEnv, ipcPrefix)
	return h
}

func (h helper) read(role string) report {
	h.t.Helper()
	var r report
	eventually(h.t, role+" report", func() bool {
		b, err := os.ReadFile(filepath.Join(h.dir, role+".json"))
		return err == nil && json.Unmarshal(b, &r) == nil
	})
	if r.Err != "" {
		h.t.Fatalf("%s: %s", role, r.Err)
	}
	return r
}

// stop asks a helper to exit and waits until it is really gone.
func (h helper) stop(role string, pid int) {
	h.t.Helper()
	_ = os.WriteFile(filepath.Join(h.dir, "stop-"+role), nil, 0o644)
	eventually(h.t, role+" to exit", func() bool { return !running(pid) })
}

func running(pid int) bool {
	p, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		return false
	}
	defer windows.CloseHandle(p)
	s, _ := windows.WaitForSingleObject(p, 0)
	return s == uint32(windows.WAIT_TIMEOUT)
}

// watchWindows records every visible window that belongs to the helper, by
// process or by title (a console or terminal is titled after the program).
func (h helper) watchWindows() (finish func(pids ...int) []string) {
	type win struct {
		pid         uint32
		class, text string
	}
	name := strings.TrimSuffix(filepath.Base(h.exe), ".exe")
	seen := map[win]bool{}
	quit, done := make(chan struct{}), make(chan struct{})
	getText := windows.NewLazySystemDLL("user32.dll").NewProc("InternalGetWindowText")
	cb := syscall.NewCallback(func(hwnd windows.HWND, _ uintptr) uintptr {
		if windows.IsWindowVisible(hwnd) {
			var w win
			var buf [512]uint16
			_, _ = windows.GetWindowThreadProcessId(hwnd, &w.pid)
			_, _ = windows.GetClassName(hwnd, &buf[0], int32(len(buf)))
			w.class = windows.UTF16ToString(buf[:])
			buf = [512]uint16{}
			_, _, _ = getText.Call(uintptr(hwnd), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
			w.text = windows.UTF16ToString(buf[:])
			seen[w] = true
		}
		return 1
	})
	go func() {
		defer close(done)
		for {
			_ = windows.EnumWindows(cb, nil)
			select {
			case <-quit:
				return
			case <-time.After(5 * time.Millisecond):
			}
		}
	}()
	return func(pids ...int) []string {
		close(quit)
		<-done
		var out []string
		for w := range seen {
			ours := strings.Contains(w.text, name)
			for _, p := range pids {
				ours = ours || int(w.pid) == p
			}
			if ours {
				out = append(out, fmt.Sprintf("%+v", w))
			}
		}
		return out
	}
}

func testPrefix(t *testing.T) {
	old := ipcPrefix
	ipcPrefix = fmt.Sprintf(`Local\ClamshellTest.%d.%d.`, os.Getpid(), time.Now().UnixNano())
	t.Cleanup(func() { ipcPrefix = old })
}

// testSystem is a system whose registry keys and folder are throwaways.
func testSystem(t *testing.T) *system {
	const parent = `Software\ClamshellTest`
	root := fmt.Sprintf(`%s\%d-%d`, parent, os.Getpid(), time.Now().UnixNano())
	s := &system{
		run: root + `\Run`, runOnce: root + `\RunOnce`, approved: root + `\Approved`, env: root + `\Environment`,
		dir: filepath.Join(t.TempDir(), "Programs", "Clamshell"), envChanged: func() {},
	}
	for _, p := range []string{s.run, s.runOnce, s.approved, s.env} {
		k, _, err := registry.CreateKey(registry.CURRENT_USER, p, registry.ALL_ACCESS)
		must(t, err)
		k.Close()
	}
	t.Cleanup(func() {
		for _, p := range []string{s.run, s.runOnce, s.approved, s.env, root} {
			if err := registry.DeleteKey(registry.CURRENT_USER, p); err != nil {
				t.Errorf("clean up %s: %v", p, err)
			}
		}
		_ = registry.DeleteKey(registry.CURRENT_USER, parent) // fails while another test uses it
	})
	return s
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(40 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatalf("timed out waiting for %s", what)
}
