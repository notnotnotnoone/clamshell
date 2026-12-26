package autostart

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const (
	exeName = "coma.exe"
	oldGlob = "coma.exe.old-*" // replaced while running, deleted once it is not
	newGlob = "coma.exe.new-*" // a copy that has not been put in place yet

	// Windows refuses an environment variable beyond this many characters.
	maxEnvValue = 32760
)

// Install copies srcExe to %LOCALAPPDATA%\Programs\Clamshell\coma.exe and puts
// that folder on the user PATH. A coma that is running from there keeps
// running its old version until it restarts.
func Install(srcExe string) (dstExe string, err error) {
	s, err := real()
	if err != nil {
		return "", err
	}
	return s.install(srcExe)
}

// Uninstall removes the startup entries, the PATH entry and the installed
// program. Thaw first: this also cancels the thaw at next login.
func Uninstall() error {
	s, err := real()
	if err != nil {
		return err
	}
	return s.uninstall()
}

// Cleanup deletes old versions that were still running during an earlier
// Install. Call it when the host starts.
func Cleanup() {
	if s, err := real(); err == nil {
		s.cleanup()
	}
}

func (s *system) install(src string) (string, error) {
	src, err := filepath.Abs(src)
	if err != nil {
		return "", err
	}
	in, err := os.Stat(src)
	if err != nil {
		return "", err
	}
	if !in.Mode().IsRegular() {
		return "", fmt.Errorf("%s is not a program", src)
	}
	if err := os.MkdirAll(s.dir, 0o755); err != nil {
		return "", err
	}
	s.cleanup()

	dst := filepath.Join(s.dir, exeName)
	if out, err := os.Stat(dst); err != nil || !os.SameFile(in, out) {
		if err := copyInPlace(src, dst); err != nil {
			return "", fmt.Errorf("install %s: %w", dst, err)
		}
		s.cleanup()
	}
	if err := s.addToPath(s.dir); err != nil {
		return dst, fmt.Errorf("installed, but could not update PATH: %w", err)
	}
	return dst, nil
}

func (s *system) uninstall() error {
	errs := []error{s.disable(), s.setRecover("", false), s.removeFromPath(s.dir)}

	exe := filepath.Join(s.dir, exeName)
	if err := os.Remove(exe); err != nil && !errors.Is(err, os.ErrNotExist) {
		// Most likely this very program. Windows cannot delete it while it runs,
		// but it can move it out of the way.
		aside := filepath.Join(os.TempDir(), "coma-removed-"+unique()+".exe")
		if os.Rename(exe, aside) != nil {
			errs = append(errs, err)
		}
	}
	s.cleanup()
	_ = os.Remove(s.dir) // only succeeds when empty, so foreign files are safe
	return errors.Join(errs...)
}

func (s *system) cleanup() {
	for _, glob := range []string{oldGlob, newGlob} {
		files, _ := filepath.Glob(filepath.Join(s.dir, glob))
		for _, f := range files {
			_ = os.Remove(f)
		}
	}
}

// copyInPlace replaces dst in one step, so an interrupted copy never leaves a
// broken program under its name.
func copyInPlace(src, dst string) error {
	want, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	if have, err := os.ReadFile(dst); err == nil && bytes.Equal(have, want) {
		return nil
	}

	tmp := dst + ".new-" + unique()
	defer os.Remove(tmp)
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o755)
	if err != nil {
		return err
	}
	_, err = f.Write(want)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}

	if err = rename(tmp, dst); err == nil {
		return nil
	}
	// A running program cannot be overwritten, but it can be renamed.
	old := dst + ".old-" + unique()
	if rename(dst, old) != nil {
		return err
	}
	if err := rename(tmp, dst); err != nil {
		return errors.Join(err, rename(old, dst))
	}
	return nil
}

func rename(from, to string) error {
	var err error
	for i := 0; i < 10; i++ {
		// Antivirus likes to hold a brand new exe open for a moment.
		if err = os.Rename(from, to); !errors.Is(err, windows.ERROR_SHARING_VIOLATION) {
			return err
		}
		time.Sleep(50 * time.Millisecond)
	}
	return err
}

func unique() string {
	return fmt.Sprintf("%d-%d", os.Getpid(), time.Now().UnixNano())
}

func (s *system) addToPath(dir string) error {
	return s.editPath(func(path string) string {
		for _, e := range strings.Split(path, ";") {
			if sameDir(e, dir) {
				return path
			}
		}
		if path != "" && !strings.HasSuffix(path, ";") {
			path += ";"
		}
		return path + dir
	})
}

func (s *system) removeFromPath(dir string) error {
	return s.editPath(func(path string) string {
		var keep []string
		for _, e := range strings.Split(path, ";") {
			if !sameDir(e, dir) {
				keep = append(keep, e)
			}
		}
		return strings.Join(keep, ";")
	})
}

// editPath rewrites the user PATH, or refuses if it could lose anything.
func (s *system) editPath(edit func(string) string) error {
	k, err := registry.OpenKey(registry.CURRENT_USER, s.env, registry.QUERY_VALUE|registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	old, typ, err := readPath(k)
	if err != nil {
		return err
	}
	path := edit(old)
	if path == old {
		return nil
	}
	switch {
	case len(utf16.Encode([]rune(path))) > maxEnvValue:
		return errors.New("PATH is full")
	case path == "":
		err = k.DeleteValue("Path")
	case typ == registry.SZ:
		err = k.SetStringValue("Path", path)
	default:
		err = k.SetExpandStringValue("Path", path)
	}
	if err != nil {
		return err
	}
	s.envChanged()
	return nil
}

// readPath returns the raw, unexpanded PATH. The registry package stops at the
// first NUL and replaces invalid characters; writing that back would destroy
// data, so anything that does not survive the round trip is an error.
func readPath(k registry.Key) (string, uint32, error) {
	n, typ, err := k.GetValue("Path", nil)
	if errors.Is(err, registry.ErrNotExist) {
		return "", registry.EXPAND_SZ, nil
	}
	if err != nil {
		return "", 0, err
	}
	if typ != registry.SZ && typ != registry.EXPAND_SZ {
		return "", 0, fmt.Errorf("PATH has unexpected registry type %d", typ)
	}
	buf := make([]byte, n+2)
	if n, _, err = k.GetValue("Path", buf); err != nil {
		return "", 0, err
	}
	raw := make([]uint16, n/2)
	for i := range raw {
		raw[i] = uint16(buf[2*i]) | uint16(buf[2*i+1])<<8
	}
	for len(raw) > 0 && raw[len(raw)-1] == 0 {
		raw = raw[:len(raw)-1]
	}
	path := string(utf16.Decode(raw))
	back := utf16.Encode([]rune(path))
	same := len(back) == len(raw) && !strings.ContainsRune(path, 0)
	for i := 0; same && i < len(raw); i++ {
		same = back[i] == raw[i]
	}
	if !same {
		return "", 0, errors.New("PATH contains invalid characters, not touching it")
	}
	return path, typ, nil
}

func sameDir(entry, dir string) bool {
	clean := func(p string) string {
		p = strings.Trim(strings.TrimSpace(p), `"`)
		if x, err := registry.ExpandString(p); err == nil {
			p = x
		}
		return strings.TrimRight(strings.ReplaceAll(p, "/", `\`), `\`)
	}
	e := clean(entry)
	return e != "" && strings.EqualFold(e, clean(dir))
}

var (
	user32                 = windows.NewLazySystemDLL("user32.dll")
	procSendMessageTimeout = user32.NewProc("SendMessageTimeoutW")
	procFindWindow         = user32.NewProc("FindWindowW")
)

// broadcastSettingChange lets Explorer and terminals pick up a new PATH. The
// timeout Windows offers is per window, so a few slow ones could add up; the
// wait is capped here and the rest is told in the background, or not at all if
// the program exits. Explorer goes first: it starts the user's next terminal.
func broadcastSettingChange(area string) {
	const (
		hwndBroadcast   = 0xffff
		wmSettingChange = 0x001a
		smtoAbortIfHung = 0x0002
	)
	p, err := windows.UTF16PtrFromString(area)
	if err != nil {
		return
	}
	tray, err := windows.UTF16PtrFromString("Shell_TrayWnd")
	if err != nil {
		return
	}
	send := func(hwnd uintptr) {
		_, _, _ = procSendMessageTimeout.Call(hwnd, wmSettingChange, 0, uintptr(unsafe.Pointer(p)), smtoAbortIfHung, 500, 0)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		if explorer, _, _ := procFindWindow.Call(uintptr(unsafe.Pointer(tray)), 0); explorer != 0 {
			send(explorer)
		}
		send(hwndBroadcast)
	}()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
	}
}
