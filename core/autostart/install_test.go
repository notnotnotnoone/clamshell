package autostart

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows/registry"
)

func fakeExe(t *testing.T, content string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "my coma.exe")
	must(t, os.WriteFile(p, []byte(content), 0o755))
	return p
}

func TestEnableDisable(t *testing.T) {
	s, exe := testSystem(t), fakeExe(t, "x")
	if s.enabled() {
		t.Fatal("enabled before Enable")
	}
	must(t, s.enable(exe))
	cmd, err := readString(s.run, runValue)
	must(t, err)
	if want := `\System32\conhost.exe" --headless "` + exe + `" host --auto`; !strings.HasSuffix(strings.ToLower(cmd), strings.ToLower(want)) || cmd[0] != '"' {
		t.Fatalf("command = %s", cmd)
	}
	if !s.enabled() {
		t.Fatal("not enabled")
	}

	k, err := registry.OpenKey(registry.CURRENT_USER, s.approved, registry.ALL_ACCESS)
	must(t, err)
	defer k.Close()
	for flag, want := range map[byte]bool{1: false, 3: false, 7: false, 0: true, 2: true, 6: true} {
		must(t, k.SetBinaryValue(runValue, []byte{flag, 0, 0, 0, 1, 2, 3, 4, 5, 6, 7, 8}))
		if s.enabled() != want {
			t.Errorf("Task Manager flag %d: enabled = %v", flag, !want)
		}
	}
	must(t, k.SetBinaryValue(runValue, []byte{3, 0, 0, 0, 1, 2, 3, 4, 5, 6, 7, 8}))
	must(t, s.enable(exe))
	if !s.enabled() {
		t.Fatal("Enable must win over an earlier Task Manager disable")
	}

	must(t, os.Remove(exe))
	if s.enabled() {
		t.Fatal("an entry whose program is gone starts nothing")
	}
	if s.enable(exe) == nil {
		t.Fatal("must refuse a missing program")
	}
	must(t, s.disable())
	must(t, s.disable())
	if _, err := readString(s.run, runValue); err != registry.ErrNotExist {
		t.Fatalf("err = %v", err)
	}
}

func TestEnableRefusesWhatWindowsWouldIgnore(t *testing.T) {
	s := testSystem(t)
	dir := filepath.Join(t.TempDir(), strings.Repeat("d", 100), strings.Repeat("e", 80))
	must(t, os.MkdirAll(dir, 0o755))
	exe := filepath.Join(dir, "coma.exe")
	must(t, os.WriteFile(exe, nil, 0o755))
	if err := s.enable(exe); err == nil {
		t.Fatal("want an error for a command over 260 characters")
	}
}

func TestRecoverOnLogin(t *testing.T) {
	s, exe := testSystem(t), fakeExe(t, "x")
	must(t, s.setRecover(exe, false))
	must(t, s.setRecover(exe, true))
	must(t, s.setRecover(exe, true))
	cmd, err := readString(s.runOnce, recoverValue)
	must(t, err)
	if !strings.HasSuffix(cmd, `--headless "`+exe+`" thaw`) {
		t.Fatalf("command = %s", cmd)
	}
	must(t, os.Remove(exe))
	must(t, s.setRecover(exe, false)) // must work even when the program is gone
	if _, err := readString(s.runOnce, recoverValue); err != registry.ErrNotExist {
		t.Fatalf("err = %v", err)
	}
}

func TestInstall(t *testing.T) {
	s := testSystem(t)
	dst, err := s.install(fakeExe(t, "v1"))
	must(t, err)
	if dst != filepath.Join(s.dir, "coma.exe") {
		t.Fatalf("dst = %s", dst)
	}
	// Leftovers of an interrupted copy and of an old version.
	must(t, os.WriteFile(dst+".new-1", []byte("hal"), 0o755))
	must(t, os.WriteFile(dst+".old-1", []byte("v0"), 0o755))
	_, err = s.install(fakeExe(t, "v2"))
	must(t, err)
	_, err = s.install(dst) // installing the installed program changes nothing
	must(t, err)
	wantFiles(t, s.dir, "coma.exe")
	if b, _ := os.ReadFile(dst); string(b) != "v2" {
		t.Fatalf("content = %q", b)
	}
	if p, _ := pathOf(t, s); p != s.dir {
		t.Fatalf("PATH = %q", p)
	}
	if _, err := s.install(filepath.Join(s.dir, "nope.exe")); err == nil {
		t.Fatal("want an error")
	}

	must(t, s.enable(dst))
	must(t, s.setRecover(dst, true))
	must(t, s.uninstall())
	must(t, s.uninstall())
	if _, err := os.Stat(s.dir); !os.IsNotExist(err) {
		t.Fatal("folder left behind")
	}
	if _, err := readString(s.run, runValue); err != registry.ErrNotExist {
		t.Fatal("Run entry left behind")
	}
	if _, err := readString(s.runOnce, recoverValue); err != registry.ErrNotExist {
		t.Fatal("RunOnce entry left behind")
	}
	if _, err := readString(s.env, "Path"); err != registry.ErrNotExist {
		t.Fatal("PATH left behind")
	}
}

func TestUninstallKeepsForeignFiles(t *testing.T) {
	s := testSystem(t)
	_, err := s.install(fakeExe(t, "v1"))
	must(t, err)
	must(t, os.WriteFile(filepath.Join(s.dir, "notes.txt"), nil, 0o644))
	must(t, s.uninstall())
	wantFiles(t, s.dir, "notes.txt")
}

func TestInstallOverARunningProgram(t *testing.T) {
	h := newHelper(t, "host")
	s := testSystem(t)
	dst, err := s.install(h.exe)
	must(t, err)
	_, err = SpawnHidden(dst)
	must(t, err)
	r := h.read("host")

	_, err = s.install(fakeExe(t, "v2"))
	must(t, err)
	if b, _ := os.ReadFile(dst); string(b) != "v2" {
		t.Fatal("new version not in place")
	}
	if !running(r.PID) {
		t.Fatal("the running program was disturbed")
	}
	if n := len(files(t, s.dir)); n != 2 {
		t.Fatalf("files = %v", files(t, s.dir))
	}
	h.stop("host", r.PID)
	eventually(t, "old version to be cleaned up", func() bool { s.cleanup(); return len(files(t, s.dir)) == 1 })
	wantFiles(t, s.dir, "coma.exe")
}

func TestUninstallWhileRunning(t *testing.T) {
	h := newHelper(t, "host")
	t.Setenv("TMP", t.TempDir()) // where the running program is moved to
	s := testSystem(t)
	dst, err := s.install(h.exe)
	must(t, err)
	_, err = SpawnHidden(dst)
	must(t, err)
	r := h.read("host")
	must(t, s.uninstall())
	if _, err := os.Stat(s.dir); !os.IsNotExist(err) {
		t.Fatal("folder left behind")
	}
	h.stop("host", r.PID)
}

func TestPathEditing(t *testing.T) {
	const dir = `C:\Users\x\AppData\Local\Programs\Clamshell`
	long := strings.Repeat(`C:\some\long\folder;`, 400) + `C:\end`
	for _, c := range []struct {
		name, before string
		typ          uint32
		after        string
		removed      string
	}{
		{"expandable stays expandable", `%USERPROFILE%\bin;C:\b`, registry.EXPAND_SZ, `%USERPROFILE%\bin;C:\b;` + dir, `%USERPROFILE%\bin;C:\b`},
		{"plain stays plain", `C:\a`, registry.SZ, `C:\a;` + dir, `C:\a`},
		{"trailing semicolon", `C:\a;`, registry.EXPAND_SZ, `C:\a;` + dir, `C:\a`},
		{"odd entries survive", `;;"C:\q;r"; C:\s ;C:\a;C:\a`, registry.EXPAND_SZ, `;;"C:\q;r"; C:\s ;C:\a;C:\a;` + dir, `;;"C:\q;r"; C:\s ;C:\a;C:\a`},
		{"longer than setx allows", long, registry.EXPAND_SZ, long + ";" + dir, long},
		{"already there, spelled differently", `C:\a;"` + strings.ToUpper(dir) + `\";C:\b`, registry.EXPAND_SZ, `C:\a;"` + strings.ToUpper(dir) + `\";C:\b`, `C:\a;C:\b`},
		{"similar folder is not ours", dir + `2;C:\` + `b`, registry.EXPAND_SZ, dir + `2;C:\b;` + dir, dir + `2;C:\b`},
		{"unicode", `C:\ünï\日本\😀`, registry.EXPAND_SZ, `C:\ünï\日本\😀;` + dir, `C:\ünï\日本\😀`},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := testSystem(t)
			notified := 0
			s.envChanged = func() { notified++ }
			setPath(t, s, c.before, c.typ)
			must(t, s.addToPath(dir))
			must(t, s.addToPath(dir))
			if p, typ := pathOf(t, s); p != c.after || typ != c.typ {
				t.Fatalf("added: type %d %q", typ, p)
			}
			if want := map[bool]int{true: 0, false: 1}[c.before == c.after]; notified != want {
				t.Fatalf("notified %d times, want %d", notified, want)
			}
			must(t, s.removeFromPath(dir))
			if p, typ := pathOf(t, s); p != c.removed || typ != c.typ {
				t.Fatalf("removed: type %d %q", typ, p)
			}
		})
	}
	t.Run("no PATH yet", func(t *testing.T) {
		s := testSystem(t)
		must(t, s.addToPath(dir))
		if p, typ := pathOf(t, s); p != dir || typ != registry.EXPAND_SZ {
			t.Fatalf("type %d %q", typ, p)
		}
	})
	t.Run("same folder through a variable", func(t *testing.T) {
		s := testSystem(t)
		t.Setenv("CLAMSHELL_TEST_ROOT", `C:\Users\x`)
		before := `%CLAMSHELL_TEST_ROOT%\AppData\Local\Programs\Clamshell`
		setPath(t, s, before, registry.EXPAND_SZ)
		must(t, s.addToPath(dir))
		if p, _ := pathOf(t, s); p != before {
			t.Fatalf("PATH = %q", p)
		}
	})
	t.Run("never rewrites what it cannot read back exactly", func(t *testing.T) {
		s := testSystem(t)
		k, err := registry.OpenKey(registry.CURRENT_USER, s.env, registry.ALL_ACCESS)
		must(t, err)
		defer k.Close()
		must(t, k.SetDWordValue("Path", 7))
		if s.addToPath(dir) == nil {
			t.Error("accepted a number")
		}
		setPath(t, s, strings.Repeat("x", maxEnvValue), registry.EXPAND_SZ)
		if s.addToPath(dir) == nil {
			t.Error("grew PATH beyond what Windows accepts")
		}
		if p, _ := pathOf(t, s); len(p) != maxEnvValue {
			t.Error("PATH was changed")
		}
	})
}

func TestBroadcastDoesNotHang(t *testing.T) {
	start := time.Now()
	broadcastSettingChange("ClamshellTest") // an area nothing reacts to
	if d := time.Since(start); d > 4*time.Second {
		t.Fatalf("took %v", d)
	}
}

// Read-only: the real user PATH must survive our reader.
func TestRealPathIsReadable(t *testing.T) {
	k, err := registry.OpenKey(registry.CURRENT_USER, "Environment", registry.QUERY_VALUE)
	must(t, err)
	defer k.Close()
	if _, _, err := readPath(k); err != nil {
		t.Fatal(err)
	}
}

func setPath(t *testing.T, s *system, v string, typ uint32) {
	t.Helper()
	k, err := registry.OpenKey(registry.CURRENT_USER, s.env, registry.SET_VALUE)
	must(t, err)
	defer k.Close()
	if typ == registry.SZ {
		must(t, k.SetStringValue("Path", v))
	} else {
		must(t, k.SetExpandStringValue("Path", v))
	}
}

func pathOf(t *testing.T, s *system) (string, uint32) {
	t.Helper()
	k, err := registry.OpenKey(registry.CURRENT_USER, s.env, registry.QUERY_VALUE)
	must(t, err)
	defer k.Close()
	v, typ, err := k.GetStringValue("Path")
	must(t, err)
	return v, typ
}

func files(t *testing.T, dir string) []string {
	t.Helper()
	es, err := os.ReadDir(dir)
	must(t, err)
	var out []string
	for _, e := range es {
		out = append(out, e.Name())
	}
	return out
}

func wantFiles(t *testing.T, dir string, want ...string) {
	t.Helper()
	if got := files(t, dir); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("files = %v, want %v", got, want)
	}
}
