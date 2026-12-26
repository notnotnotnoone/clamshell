package prompt

import (
	"errors"
	"os"
	"path/filepath"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var procReplaceFile = windows.NewLazySystemDLL("kernel32.dll").NewProc("ReplaceFileW")

// writeFile replaces path in one step, so a crash leaves either the old or the new content.
func writeFile(path string, data []byte) (err error) {
	// Dotfile setups symlink these files; replace the target, not the link.
	if real, err := filepath.EvalSymlinks(path); err == nil {
		path = real
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".coma-*.tmp")
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			os.Remove(tmp.Name())
		}
	}()
	_, err = tmp.Write(data)
	if err == nil {
		err = tmp.Sync()
	}
	if e := tmp.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	// Editors and virus scanners hold files open for a moment.
	for range 10 {
		if err = replace(tmp.Name(), path); !errors.Is(err, windows.ERROR_SHARING_VIOLATION) {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if err != nil {
		return &os.PathError{Op: "replace", Path: path, Err: err}
	}
	return nil
}

// replace uses ReplaceFile because, unlike a rename, it keeps the permissions and attributes of an existing file.
func replace(from, to string) error {
	if _, err := os.Stat(to); os.IsNotExist(err) {
		return os.Rename(from, to)
	}
	f, err := windows.UTF16PtrFromString(from)
	if err != nil {
		return err
	}
	t, err := windows.UTF16PtrFromString(to)
	if err != nil {
		return err
	}
	const ignoreMergeErrors = 2
	r, _, e := procReplaceFile.Call(uintptr(unsafe.Pointer(t)), uintptr(unsafe.Pointer(f)), 0, ignoreMergeErrors, 0, 0)
	if r == 0 {
		return e
	}
	return nil
}
