package lid

import (
	"fmt"
	"runtime"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	wmClose           = 0x0010
	wmQueryEndSession = 0x0011
	wmEndSession      = 0x0016
	wmTimer           = 0x0113
	wmPowerBroadcast  = 0x0218
	wmRefreshLid      = 0x8000 // WM_APP
	wmStop            = 0x8001

	pbtSuspend            = 0x0004
	pbtResumeCritical     = 0x0006
	pbtResumeSuspend      = 0x0007
	pbtResumeAutomatic    = 0x0012
	pbtPowerSettingChange = 0x8013

	wsPopup        = 0x80000000
	wsExToolWindow = 0x00000080
	wsExNoActivate = 0x08000000

	inputTimer   = 1
	inputTimerMs = 500

	deviceNotifyWindowHandle = 0
	shutdownFirst            = 0x3FF
)

var (
	guidLidSwitch     = windows.GUID{Data1: 0xBA3E0F4D, Data2: 0xB817, Data3: 0x4094, Data4: [8]byte{0xA2, 0xD1, 0xD5, 0x63, 0x79, 0xE6, 0xA0, 0xF3}}
	guidConsoleScreen = windows.GUID{Data1: 0x6FE69556, Data2: 0x704A, Data3: 0x47A0, Data4: [8]byte{0x8F, 0x24, 0xC2, 0x8D, 0x93, 0x6F, 0xDA, 0x47}}
	guidPowerSource   = windows.GUID{Data1: 0x5D3E9A59, Data2: 0xE9D5, Data3: 0x4B00, Data4: [8]byte{0xA6, 0xBD, 0xFF, 0x34, 0xFF, 0x51, 0x65, 0x48}}

	user32   = windows.NewLazySystemDLL("user32.dll")
	kernel32 = windows.NewLazySystemDLL("kernel32.dll")

	procGetModuleHandleW                    = kernel32.NewProc("GetModuleHandleW")
	procSetProcessShutdownParameters        = kernel32.NewProc("SetProcessShutdownParameters")
	procRegisterClassExW                    = user32.NewProc("RegisterClassExW")
	procCreateWindowExW                     = user32.NewProc("CreateWindowExW")
	procDestroyWindow                       = user32.NewProc("DestroyWindow")
	procDefWindowProcW                      = user32.NewProc("DefWindowProcW")
	procGetMessageW                         = user32.NewProc("GetMessageW")
	procDispatchMessageW                    = user32.NewProc("DispatchMessageW")
	procPostMessageW                        = user32.NewProc("PostMessageW")
	procSetTimer                            = user32.NewProc("SetTimer")
	procKillTimer                           = user32.NewProc("KillTimer")
	procGetLastInputInfo                    = user32.NewProc("GetLastInputInfo")
	procPostQuitMessage                     = user32.NewProc("PostQuitMessage")
	procRegisterPowerSettingNotification    = user32.NewProc("RegisterPowerSettingNotification")
	procUnregisterPowerSettingNotification  = user32.NewProc("UnregisterPowerSettingNotification")
	procRegisterSuspendResumeNotification   = user32.NewProc("RegisterSuspendResumeNotification")
	procUnregisterSuspendResumeNotification = user32.NewProc("UnregisterSuspendResumeNotification")
)

type wndClassExW struct {
	CbSize        uint32
	Style         uint32
	LpfnWndProc   uintptr
	CbClsExtra    int32
	CbWndExtra    int32
	HInstance     uintptr
	HIcon         uintptr
	HCursor       uintptr
	HbrBackground uintptr
	LpszMenuName  *uint16
	LpszClassName *uint16
	HIconSm       uintptr
}

type msg struct {
	Hwnd    uintptr
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	X, Y    int32
}

// powerSetting is POWERBROADCAST_SETTING with the DWORD payload that every
// setting used here has.
type powerSetting struct {
	Setting    windows.GUID
	DataLength uint32
	Data       uint32
}

func tick() uint32 { return uint32(windows.DurationSinceBoot().Milliseconds()) }

// lastInput returns the tick count of the latest user input. If Windows cannot
// tell, someone is assumed to be there: a needless thaw beats being stuck.
var lastInput = func() uint32 {
	info := struct{ size, time uint32 }{size: 8}
	if r, _, _ := procGetLastInputInfo.Call(uintptr(unsafe.Pointer(&info))); r == 0 {
		return tick()
	}
	return info.time
}

var className = windows.StringToUTF16Ptr("ClamshellWatcher")

var registerClass = sync.OnceValue(func() error {
	hInst, _, _ := procGetModuleHandleW.Call(0)
	wc := wndClassExW{
		LpfnWndProc:   syscall.NewCallback(wndProc),
		HInstance:     hInst,
		LpszClassName: className,
	}
	wc.CbSize = uint32(unsafe.Sizeof(wc))
	if atom, _, err := procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc))); atom == 0 {
		return fmt.Errorf("RegisterClassExW: %w", err)
	}
	return nil
})

// watchers is keyed by window thread. A window's messages only ever run on the
// thread that created it, so this also covers the ones that arrive before
// CreateWindowExW has returned a handle.
var (
	watchersMu sync.RWMutex
	watchers   = map[uint32]*Watcher{}
)

func start(hold time.Duration) (*Watcher, error) {
	if err := registerClass(); err != nil {
		return nil, err
	}
	// Go first at shutdown: frozen apps can only answer Windows once thawed.
	procSetProcessShutdownParameters.Call(shutdownFirst, 0)

	w := newWatcher(hold)
	ready := make(chan error, 1)
	w.wg.Add(1)
	go w.run(ready)
	if err := <-ready; err != nil {
		w.Stop()
		return nil, err
	}
	return w, nil
}

func (w *Watcher) run(ready chan<- error) {
	defer w.wg.Done()
	// Never unlocked: the thread dies with the goroutine, so no leftover message
	// can reach a later watcher.
	runtime.LockOSThread()
	defer w.finish()

	tid := windows.GetCurrentThreadId()
	watchersMu.Lock()
	watchers[tid] = w
	watchersMu.Unlock()
	defer func() {
		watchersMu.Lock()
		delete(watchers, tid)
		watchersMu.Unlock()
	}()

	// Top-level because message-only windows never get WM_ENDSESSION. It is never
	// shown, and a tool window has no taskbar entry.
	hInst, _, _ := procGetModuleHandleW.Call(0)
	hwnd, _, err := procCreateWindowExW.Call(
		wsExToolWindow|wsExNoActivate,
		uintptr(unsafe.Pointer(className)),
		uintptr(unsafe.Pointer(className)),
		wsPopup,
		0, 0, 0, 0,
		0, 0, hInst, 0,
	)
	if hwnd == 0 {
		ready <- fmt.Errorf("CreateWindowExW: %w", err)
		return
	}
	defer procDestroyWindow.Call(hwnd)

	if err := w.registerLid(hwnd); err != nil {
		ready <- err
		return
	}
	defer func() { procUnregisterPowerSettingNotification.Call(w.lidNotify) }()

	// Best effort from here on: the lid alone is enough to work.
	for _, guid := range []*windows.GUID{&guidConsoleScreen, &guidPowerSource} {
		if h, _, _ := procRegisterPowerSettingNotification.Call(hwnd, uintptr(unsafe.Pointer(guid)), deviceNotifyWindowHandle); h != 0 {
			defer procUnregisterPowerSettingNotification.Call(h)
		}
	}
	// Modern Standby machines do not broadcast suspend and resume; they have to be
	// asked for.
	if h, _, _ := procRegisterSuspendResumeNotification.Call(hwnd, deviceNotifyWindowHandle); h != 0 {
		defer procUnregisterSuspendResumeNotification.Call(h)
	}

	w.mu.Lock()
	w.hwnd = hwnd
	w.mu.Unlock()
	ready <- nil

	var m msg
	for {
		// 0 is WM_QUIT, -1 an error.
		if r, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0); int32(r) <= 0 {
			return
		}
		procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
	}
}

// registerLid makes Windows report the current lid state. The new registration
// comes before dropping the old one so no transition falls in between.
func (w *Watcher) registerLid(hwnd uintptr) error {
	h, _, err := procRegisterPowerSettingNotification.Call(hwnd, uintptr(unsafe.Pointer(&guidLidSwitch)), deviceNotifyWindowHandle)
	if h == 0 {
		return fmt.Errorf("RegisterPowerSettingNotification: %w", err)
	}
	if w.lidNotify != 0 {
		procUnregisterPowerSettingNotification.Call(w.lidNotify)
	}
	w.lidNotify = h
	return nil
}

func wndProc(hwnd uintptr, message uint32, wParam, lParam uintptr) uintptr {
	watchersMu.RLock()
	w := watchers[windows.GetCurrentThreadId()]
	watchersMu.RUnlock()
	if w != nil {
		if ret, handled := w.handle(hwnd, message, wParam, lParam); handled {
			return ret
		}
	}
	ret, _, _ := procDefWindowProcW.Call(hwnd, uintptr(message), wParam, lParam)
	return ret
}

func (w *Watcher) handle(hwnd uintptr, message uint32, wParam, lParam uintptr) (ret uintptr, handled bool) {
	// A panic cannot unwind through Windows' frames; it would take the process
	// down with apps still frozen.
	defer func() {
		if recover() != nil {
			ret, handled = 0, false
		}
	}()

	switch message {
	case wmPowerBroadcast:
		w.powerBroadcast(hwnd, wParam, lParam)
		return 1, true
	case wmTimer:
		w.apply(func(s *state) Event { return s.input(lastInput()) })
		w.watchInput(hwnd)
		return 0, true
	case wmRefreshLid:
		w.registerLid(hwnd)
		return 0, true
	case wmStop:
		procPostQuitMessage.Call(0)
		return 0, true
	case wmQueryEndSession:
		return 1, true
	case wmEndSession:
		// wParam 0: the shutdown was cancelled.
		if wParam != 0 {
			w.endSession()
		}
		return 0, true
	case wmClose:
		// The default destroys the window, which would leave a deaf process.
		return 0, true
	}
	return 0, false
}

func (w *Watcher) powerBroadcast(hwnd, event, lParam uintptr) {
	switch event {
	case pbtSuspend:
		w.apply((*state).sleep)
	case pbtResumeAutomatic, pbtResumeSuspend, pbtResumeCritical:
		w.apply((*state).wake)
		// The lid may have moved while nothing was running.
		procPostMessageW.Call(hwnd, wmRefreshLid, 0, 0)
	case pbtPowerSettingChange:
		if lParam == 0 {
			return
		}
		// Spelled this way because vet rejects unsafe.Pointer(lParam).
		p := *(**powerSetting)(unsafe.Pointer(&lParam))
		if p.DataLength >= 4 {
			w.setting(p.Setting, p.Data)
			w.watchInput(hwnd)
		}
	}
}

// watchInput checks for input twice a second, but only while the screen is on
// and nobody has shown up yet.
func (w *Watcher) watchInput(hwnd uintptr) {
	w.mu.Lock()
	wait := w.state.awaitInput
	w.mu.Unlock()
	if wait {
		procSetTimer.Call(hwnd, inputTimer, inputTimerMs, 0)
	} else {
		procKillTimer.Call(hwnd, inputTimer)
	}
}

func (w *Watcher) setting(guid windows.GUID, v uint32) {
	w.apply(func(s *state) Event {
		switch guid {
		case guidLidSwitch:
			return s.lid(v != 0)
		case guidConsoleScreen:
			s.screen(v, tick())
			return s.input(lastInput())
		case guidPowerSource:
			return s.powerSource(v)
		}
		return Event{}
	})
}
