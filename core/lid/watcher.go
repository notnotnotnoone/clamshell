package lid

import (
	"encoding/binary"
	"fmt"
	"runtime"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	wmDestroy             = 0x0002
	wmQuit                = 0x0012
	wmPowerBroadcast      = 0x0218
	pbtPowerSettingChange = 0x8013

	hwndMessage              = ^uintptr(2) // (HWND)-3
	deviceNotifyWindowHandle = 0
	errorClassAlreadyExists  = 1410
)

// GUID_LIDSWITCH_STATE_CHANGE: {BA3E0F4D-B817-4094-A2D1-D56379E6A0F3}
var guidLidswitchStateChange = windows.GUID{
	Data1: 0xBA3E0F4D,
	Data2: 0xB817,
	Data3: 0x4094,
	Data4: [8]byte{0xA2, 0xD1, 0xD5, 0x63, 0x79, 0xE6, 0xA0, 0xF3},
}

// GUID_CONSOLE_DISPLAY_STATE: {6FE69556-704A-47A0-8F24-C28D936FDA47}
var guidConsoleDisplayState = windows.GUID{
	Data1: 0x6FE69556,
	Data2: 0x704A,
	Data3: 0x47A0,
	Data4: [8]byte{0x8F, 0x24, 0xC2, 0x8D, 0x93, 0x6F, 0xDA, 0x47},
}

// GUID_CONSOLE_DISPLAY_STATE values (2 = dimmed).
const (
	displayOff uint32 = 0
	displayOn  uint32 = 1
)

var (
	user32   = windows.NewLazySystemDLL("user32.dll")
	kernel32 = windows.NewLazySystemDLL("kernel32.dll")

	procGetModuleHandleW                   = kernel32.NewProc("GetModuleHandleW")
	procRegisterClassExW                   = user32.NewProc("RegisterClassExW")
	procCreateWindowExW                    = user32.NewProc("CreateWindowExW")
	procDestroyWindow                      = user32.NewProc("DestroyWindow")
	procDefWindowProcW                     = user32.NewProc("DefWindowProcW")
	procGetMessageW                        = user32.NewProc("GetMessageW")
	procTranslateMessage                   = user32.NewProc("TranslateMessage")
	procDispatchMessageW                   = user32.NewProc("DispatchMessageW")
	procPostThreadMessageW                 = user32.NewProc("PostThreadMessageW")
	procRegisterPowerSettingNotification   = user32.NewProc("RegisterPowerSettingNotification")
	procUnregisterPowerSettingNotification = user32.NewProc("UnregisterPowerSettingNotification")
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

type point struct {
	X int32
	Y int32
}

type msg struct {
	Hwnd    uintptr
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	Pt      point
}

// Event represents a laptop lid state transition.
type Event struct {
	Open bool
}

// Watcher listens for Windows lid-switch power setting notifications or
// simulated events in tests.
type Watcher struct {
	events     chan Event
	done       chan struct{}
	stopOnce   sync.Once
	threadID   uint32
	hwnd       uintptr
	notify     uintptr
	sim        bool
	hasInitial bool
	lastOpen   bool

	displayNotify uintptr
	lidWasClosed  bool
	displayWasOff bool
}

var (
	watchersMu sync.RWMutex
	watchers   = make(map[uintptr]*Watcher)

	wndProcOnce sync.Once
	wndProcPtr  uintptr
)

func registerWatcher(hwnd uintptr, w *Watcher) {
	watchersMu.Lock()
	watchers[hwnd] = w
	watchersMu.Unlock()
}

func unregisterWatcher(hwnd uintptr) {
	watchersMu.Lock()
	delete(watchers, hwnd)
	watchersMu.Unlock()
}

func lookupWatcher(hwnd uintptr) *Watcher {
	watchersMu.RLock()
	w := watchers[hwnd]
	watchersMu.RUnlock()
	return w
}

func getWndProc() uintptr {
	wndProcOnce.Do(func() {
		wndProcPtr = syscall.NewCallback(wndProc)
	})
	return wndProcPtr
}

// handleState suppresses the initial current-state broadcast sent by Windows
// upon RegisterPowerSettingNotification as well as duplicate state broadcasts,
// returning true only on an actual lid state transition.
func (w *Watcher) handleState(open bool) bool {
	if !open {
		w.lidWasClosed = true
	}
	if !w.hasInitial {
		w.hasInitial = true
		w.lastOpen = open
		return false
	}
	if open == w.lastOpen {
		return false
	}
	w.lastOpen = open
	return true
}

// handleDisplay reports true when the screen wakes from off on a lid that has
// been open the whole time. A screen timeout causes no lid transition, so this
// is the only sign that the user is back.
func (w *Watcher) handleDisplay(state uint32) bool {
	switch state {
	case displayOff:
		w.displayWasOff = true
	case displayOn:
		woke := w.displayWasOff
		w.displayWasOff = false
		return woke && w.hasInitial && w.lastOpen && !w.lidWasClosed
	}
	return false
}

func wndProc(hwnd uintptr, uMsg uint32, wParam uintptr, lParam uintptr) uintptr {
	switch uMsg {
	case wmPowerBroadcast:
		if wParam == pbtPowerSettingChange && lParam != 0 {
			ptr := *(*unsafe.Pointer)(unsafe.Pointer(&lParam))
			hdr := unsafe.Slice((*byte)(ptr), 20)
			dataLen := binary.LittleEndian.Uint32(hdr[16:20])
			if dataLen <= 4096 {
				buf := unsafe.Slice((*byte)(ptr), 20+int(dataLen))
				if w := lookupWatcher(hwnd); w != nil {
					if open, ok := ParsePowerSetting(buf); ok {
						if w.handleState(open) {
							w.emit(Event{Open: open})
						}
					} else if state, ok := parseSettingValue(buf, guidConsoleDisplayState); ok {
						if w.handleDisplay(state) {
							w.emit(Event{Open: true})
						}
					}
				}
			}
			return 1
		}
	case wmDestroy:
		unregisterWatcher(hwnd)
		return 0
	}
	ret, _, _ := procDefWindowProcW.Call(hwnd, uintptr(uMsg), wParam, lParam)
	return ret
}

// ParsePowerSetting parses a raw POWERBROADCAST_SETTING struct buffer for
// GUID_LIDSWITCH_STATE_CHANGE (DWORD 0 = closed, non-zero = open).
func ParsePowerSetting(data []byte) (open bool, ok bool) {
	val, ok := parseSettingValue(data, guidLidswitchStateChange)
	return ok && val != 0, ok
}

func (w *Watcher) emit(ev Event) {
	select {
	case w.events <- ev:
	default:
	}
}

// parseSettingValue returns the DWORD payload if data is a setting for want.
func parseSettingValue(data []byte, want windows.GUID) (uint32, bool) {
	if len(data) < 24 {
		return 0, false
	}
	g := windows.GUID{
		Data1: binary.LittleEndian.Uint32(data[0:4]),
		Data2: binary.LittleEndian.Uint16(data[4:6]),
		Data3: binary.LittleEndian.Uint16(data[6:8]),
	}
	copy(g.Data4[:], data[8:16])
	if g != want {
		return 0, false
	}
	dataLen := binary.LittleEndian.Uint32(data[16:20])
	if dataLen < 4 || uint64(len(data)) < 20+uint64(dataLen) {
		return 0, false
	}
	return binary.LittleEndian.Uint32(data[20:24]), true
}

// Start creates a message-only window on an OS-locked thread, registers for
// GUID_LIDSWITCH_STATE_CHANGE notifications, and pumps Win32 messages.
func Start() (*Watcher, error) {
	w := &Watcher{
		events: make(chan Event, 16),
		done:   make(chan struct{}),
	}
	ready := make(chan error, 1)

	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		defer close(w.done)

		w.threadID = windows.GetCurrentThreadId()

		hInst, _, _ := procGetModuleHandleW.Call(0)
		className, err := windows.UTF16PtrFromString("ClamshellLidWatcherClass")
		if err != nil {
			ready <- err
			close(w.events)
			return
		}
		winName, err := windows.UTF16PtrFromString("ClamshellLidWatcher")
		if err != nil {
			ready <- err
			close(w.events)
			return
		}

		wc := wndClassExW{
			CbSize:        uint32(unsafe.Sizeof(wndClassExW{})),
			LpfnWndProc:   getWndProc(),
			HInstance:     hInst,
			LpszClassName: className,
		}
		atom, _, regErr := procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))
		if atom == 0 && regErr != syscall.Errno(errorClassAlreadyExists) {
			ready <- fmt.Errorf("RegisterClassExW: %w", regErr)
			close(w.events)
			return
		}

		hwnd, _, createErr := procCreateWindowExW.Call(
			0,
			uintptr(unsafe.Pointer(className)),
			uintptr(unsafe.Pointer(winName)),
			0,
			0, 0, 0, 0,
			hwndMessage,
			0,
			hInst,
			0,
		)
		if hwnd == 0 {
			ready <- fmt.Errorf("CreateWindowExW: %w", createErr)
			close(w.events)
			return
		}
		w.hwnd = hwnd
		registerWatcher(hwnd, w)

		notify, _, notifyErr := procRegisterPowerSettingNotification.Call(
			hwnd,
			uintptr(unsafe.Pointer(&guidLidswitchStateChange)),
			deviceNotifyWindowHandle,
		)
		if notify == 0 {
			unregisterWatcher(hwnd)
			procDestroyWindow.Call(hwnd)
			ready <- fmt.Errorf("RegisterPowerSettingNotification: %w", notifyErr)
			close(w.events)
			return
		}
		w.notify = notify

		// Best effort: without it the lid transition still thaws.
		w.displayNotify, _, _ = procRegisterPowerSettingNotification.Call(
			hwnd,
			uintptr(unsafe.Pointer(&guidConsoleDisplayState)),
			deviceNotifyWindowHandle,
		)

		ready <- nil

		var m msg
		for {
			ret, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
			if int32(ret) <= 0 {
				break
			}
			procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
			procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
		}

		if w.notify != 0 {
			procUnregisterPowerSettingNotification.Call(w.notify)
		}
		if w.displayNotify != 0 {
			procUnregisterPowerSettingNotification.Call(w.displayNotify)
		}
		if w.hwnd != 0 {
			unregisterWatcher(w.hwnd)
			procDestroyWindow.Call(w.hwnd)
		}
		close(w.events)
	}()

	if err := <-ready; err != nil {
		<-w.done
		return nil, err
	}
	return w, nil
}

// NewSimulated returns a Watcher backed by a send-only event channel for
// --simulate-lid and unit tests without touching Win32 windows.
func NewSimulated() (*Watcher, chan<- Event) {
	ch := make(chan Event, 16)
	w := &Watcher{
		events: ch,
		done:   make(chan struct{}),
		sim:    true,
	}
	return w, ch
}

// Events returns the channel receiving lid-switch events.
func (w *Watcher) Events() <-chan Event {
	return w.events
}

// Stop unregisters notifications, posts WM_QUIT, and waits for shutdown.
func (w *Watcher) Stop() {
	w.stopOnce.Do(func() {
		if w.sim {
			close(w.done)
			return
		}
		if w.threadID != 0 {
			procPostThreadMessageW.Call(uintptr(w.threadID), wmQuit, 0, 0)
		}
		<-w.done
	})
}
