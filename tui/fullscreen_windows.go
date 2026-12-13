//go:build windows

package tui

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	user32               = windows.NewLazySystemDLL("user32.dll")
	kernel32             = windows.NewLazySystemDLL("kernel32.dll")
	procGetConsoleWindow = kernel32.NewProc("GetConsoleWindow")
	procGetForeground    = user32.NewProc("GetForegroundWindow")
	procIsWindowVisible  = user32.NewProc("IsWindowVisible")
	procGetWindowRect    = user32.NewProc("GetWindowRect")
	procMonitorFromWin   = user32.NewProc("MonitorFromWindow")
	procGetMonitorInfoW  = user32.NewProc("GetMonitorInfoW")
	procSendInput        = user32.NewProc("SendInput")
)

const (
	monitorDefaultToNearest = 2
	inputKeyboard           = 1
	keyeventfKeyUp          = 0x0002
	vkReturn                = 0x0D
	vkMenu                  = 0x12
)

type winRect struct {
	Left   int32
	Top    int32
	Right  int32
	Bottom int32
}

type monitorInfo struct {
	cbSize    uint32
	rcMonitor winRect
	rcWork    winRect
	dwFlags   uint32
}

type keybdInput struct {
	wVk         uint16
	wScan       uint16
	dwFlags     uint32
	time        uint32
	dwExtraInfo uintptr
}

type winInput struct {
	inputType uint32
	_         uint32
	ki        keybdInput
	_         [8]byte
}

func activeTerminalWindow() uintptr {
	hwnd, _, _ := procGetForeground.Call()
	if hwnd != 0 {
		return hwnd
	}
	chwnd, _, _ := procGetConsoleWindow.Call()
	if chwnd != 0 {
		vis, _, _ := procIsWindowVisible.Call(chwnd)
		if vis != 0 {
			return chwnd
		}
	}
	return 0
}

func isWindowFullscreen(hwnd uintptr) bool {
	if hwnd == 0 {
		return false
	}
	var wr winRect
	r1, _, _ := procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&wr)))
	if r1 == 0 {
		return false
	}
	mon, _, _ := procMonitorFromWin.Call(hwnd, monitorDefaultToNearest)
	if mon == 0 {
		return false
	}
	var mi monitorInfo
	mi.cbSize = uint32(unsafe.Sizeof(mi))
	r2, _, _ := procGetMonitorInfoW.Call(mon, uintptr(unsafe.Pointer(&mi)))
	if r2 == 0 {
		return false
	}
	return wr.Left <= mi.rcMonitor.Left &&
		wr.Top <= mi.rcMonitor.Top &&
		wr.Right >= mi.rcMonitor.Right &&
		wr.Bottom >= mi.rcMonitor.Bottom
}

func sendAltEnter() {
	inputs := [4]winInput{
		{inputType: inputKeyboard, ki: keybdInput{wVk: vkMenu}},
		{inputType: inputKeyboard, ki: keybdInput{wVk: vkReturn}},
		{inputType: inputKeyboard, ki: keybdInput{wVk: vkReturn, dwFlags: keyeventfKeyUp}},
		{inputType: inputKeyboard, ki: keybdInput{wVk: vkMenu, dwFlags: keyeventfKeyUp}},
	}
	_, _, _ = procSendInput.Call(
		uintptr(len(inputs)),
		uintptr(unsafe.Pointer(&inputs[0])),
		unsafe.Sizeof(inputs[0]),
	)
}

// setTerminalFullscreen toggles Alt+Enter when entering or exiting fullscreen so
// the host terminal (Windows Terminal or conhost) fills the screen during coma.
// Returns true if a toggle was sent.
func setTerminalFullscreen(enter bool) bool {
	hwnd := activeTerminalWindow()
	if hwnd == 0 {
		return false
	}
	fs := isWindowFullscreen(hwnd)
	if enter && !fs {
		sendAltEnter()
		return true
	}
	if !enter && fs {
		sendAltEnter()
		return true
	}
	return false
}
