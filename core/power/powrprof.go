package power

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

// system is the raw Windows power API. GUIDs are lower case without braces.
type system interface {
	schemes() ([]string, error)
	active() (string, error)
	setActive(scheme string) error
	duplicate(scheme, as string) (string, error) // returns the GUID the copy got
	remove(scheme string) error
	name(scheme string) (string, error)
	setName(scheme, name string) error
	read(scheme string, s setting, src source) (uint32, error)
	write(scheme string, s setting, src source, value uint32) error
}

type setting struct{ sub, id string }

type source bool

const (
	onAC source = false
	onDC source = true
)

var guidRe = regexp.MustCompile(`^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$`)

func normalize(guid string) (string, error) {
	g := strings.ToLower(strings.Trim(guid, "{} "))
	if !guidRe.MatchString(g) {
		return "", fmt.Errorf("invalid power GUID %q", guid)
	}
	return g, nil
}

var (
	powrprof              = windows.NewLazySystemDLL("powrprof.dll")
	procEnumerate         = powrprof.NewProc("PowerEnumerate")
	procGetActiveScheme   = powrprof.NewProc("PowerGetActiveScheme")
	procSetActiveScheme   = powrprof.NewProc("PowerSetActiveScheme")
	procDuplicateScheme   = powrprof.NewProc("PowerDuplicateScheme")
	procDeleteScheme      = powrprof.NewProc("PowerDeleteScheme")
	procReadFriendlyName  = powrprof.NewProc("PowerReadFriendlyName")
	procWriteFriendlyName = powrprof.NewProc("PowerWriteFriendlyName")
	procReadAC            = powrprof.NewProc("PowerReadACValueIndex")
	procReadDC            = powrprof.NewProc("PowerReadDCValueIndex")
	procWriteAC           = powrprof.NewProc("PowerWriteACValueIndex")
	procWriteDC           = powrprof.NewProc("PowerWriteDCValueIndex")
)

const accessScheme = 16 // ACCESS_SCHEME

type winPower struct{}

// call runs a powrprof function; they all return a Win32 error code directly.
// The directive keeps what args point to off the stack, which moves when it grows.
//
//go:uintptrescapes
func call(p *windows.LazyProc, args ...uintptr) error {
	if r, _, _ := p.Call(args...); r != 0 {
		return fmt.Errorf("%s: %w", p.Name, windows.Errno(r))
	}
	return nil
}

func toGUID(s string) (*windows.GUID, error) {
	n, err := normalize(s)
	if err != nil {
		return nil, err
	}
	g, err := windows.GUIDFromString("{" + n + "}")
	return &g, err
}

func fromGUID(g windows.GUID) string {
	return strings.ToLower(strings.Trim(g.String(), "{}"))
}

// takeGUID copies a GUID allocated by powrprof and frees it.
func takeGUID(p *windows.GUID) (string, error) {
	if p == nil {
		return "", errors.New("powrprof returned no GUID")
	}
	s := fromGUID(*p)
	windows.LocalFree(windows.Handle(unsafe.Pointer(p)))
	return s, nil
}

func (winPower) schemes() ([]string, error) {
	var out []string
	for i := uintptr(0); ; i++ {
		var g windows.GUID
		size := uint32(unsafe.Sizeof(g))
		err := call(procEnumerate, 0, 0, 0, accessScheme, i,
			uintptr(unsafe.Pointer(&g)), uintptr(unsafe.Pointer(&size)))
		if errors.Is(err, windows.ERROR_NO_MORE_ITEMS) {
			return out, nil
		}
		if err != nil {
			return nil, err
		}
		out = append(out, fromGUID(g))
	}
}

func (winPower) active() (string, error) {
	var p *windows.GUID
	if err := call(procGetActiveScheme, 0, uintptr(unsafe.Pointer(&p))); err != nil {
		return "", err
	}
	return takeGUID(p)
}

func (winPower) setActive(scheme string) error {
	g, err := toGUID(scheme)
	if err != nil {
		return err
	}
	return call(procSetActiveScheme, 0, uintptr(unsafe.Pointer(g)))
}

func (winPower) duplicate(scheme, as string) (string, error) {
	g, err := toGUID(scheme)
	if err != nil {
		return "", err
	}
	dst, err := toGUID(as)
	if err != nil {
		return "", err
	}
	p := dst
	if err := call(procDuplicateScheme, 0, uintptr(unsafe.Pointer(g)), uintptr(unsafe.Pointer(&p))); err != nil {
		return "", err
	}
	if p != dst { // Windows allocated one of its own after all
		return takeGUID(p)
	}
	return as, nil
}

func (winPower) remove(scheme string) error {
	g, err := toGUID(scheme)
	if err != nil {
		return err
	}
	return call(procDeleteScheme, 0, uintptr(unsafe.Pointer(g)))
}

func (winPower) name(scheme string) (string, error) {
	g, err := toGUID(scheme)
	if err != nil {
		return "", err
	}
	buf := make([]uint16, 256)
	for {
		size := uint32(len(buf) * 2) // bytes
		err := call(procReadFriendlyName, 0, uintptr(unsafe.Pointer(g)), 0, 0,
			uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&size)))
		if errors.Is(err, windows.ERROR_MORE_DATA) && int(size) > len(buf)*2 {
			buf = make([]uint16, size/2+1)
			continue
		}
		if err != nil {
			return "", err
		}
		return windows.UTF16ToString(buf), nil
	}
}

func (winPower) setName(scheme, name string) error {
	g, err := toGUID(scheme)
	if err != nil {
		return err
	}
	buf, err := windows.UTF16FromString(name)
	if err != nil {
		return err
	}
	return call(procWriteFriendlyName, 0, uintptr(unsafe.Pointer(g)), 0, 0,
		uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)*2))
}

func (s setting) guids(scheme string) (g, sub, id *windows.GUID, err error) {
	if g, err = toGUID(scheme); err != nil {
		return
	}
	if sub, err = toGUID(s.sub); err != nil {
		return
	}
	id, err = toGUID(s.id)
	return
}

func (winPower) read(scheme string, s setting, src source) (uint32, error) {
	g, sub, id, err := s.guids(scheme)
	if err != nil {
		return 0, err
	}
	proc := procReadAC
	if src == onDC {
		proc = procReadDC
	}
	var v uint32
	err = call(proc, 0, uintptr(unsafe.Pointer(g)), uintptr(unsafe.Pointer(sub)),
		uintptr(unsafe.Pointer(id)), uintptr(unsafe.Pointer(&v)))
	return v, err
}

func (winPower) write(scheme string, s setting, src source, value uint32) error {
	g, sub, id, err := s.guids(scheme)
	if err != nil {
		return err
	}
	proc := procWriteAC
	if src == onDC {
		proc = procWriteDC
	}
	return call(proc, 0, uintptr(unsafe.Pointer(g)), uintptr(unsafe.Pointer(sub)),
		uintptr(unsafe.Pointer(id)), uintptr(value))
}
