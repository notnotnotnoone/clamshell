package lid

import (
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	procGetDisplayConfigBufferSizes = user32.NewProc("GetDisplayConfigBufferSizes")
	procQueryDisplayConfig          = user32.NewProc("QueryDisplayConfig")
	procDisplayConfigGetDeviceInfo  = user32.NewProc("DisplayConfigGetDeviceInfo")
)

const (
	qdcOnlyActivePaths = 2

	deviceInfoGetAdapterName = 4

	techLVDS                = 6
	techDisplayPortEmbedded = 11
	techUDIEmbedded         = 13
	techMiracast            = 15
	techIndirectVirtual     = 17
	techInternal            = 0x80000000
)

// displayPath is DISPLAYCONFIG_PATH_INFO.
type displayPath struct {
	SourceAdapter    windows.LUID
	SourceID         uint32
	SourceMode       uint32
	SourceStatus     uint32
	TargetAdapter    windows.LUID
	TargetID         uint32
	TargetMode       uint32
	Technology       uint32
	Rotation         uint32
	Scaling          uint32
	RefreshNum       uint32
	RefreshDen       uint32
	ScanLineOrdering uint32
	TargetAvailable  int32
	TargetStatus     uint32
	Flags            uint32
}

// displayMode is DISPLAYCONFIG_MODE_INFO, which QueryDisplayConfig insists on
// filling in.
type displayMode [64]byte

type adapterName struct {
	Type    uint32
	Size    uint32
	Adapter windows.LUID
	ID      uint32
	Path    [128]uint16
}

// ExternalDisplay reports whether a physical screen other than the built-in one
// is in use: wired, USB (DisplayLink) or wireless (Miracast). Software displays
// such as spacedesk or remote-desktop drivers do not count, because some stay
// active with nobody watching and would keep Coma off for good. False if
// Windows cannot tell.
func ExternalDisplay() bool {
	for _, p := range activePaths() {
		if p.TargetAvailable != 0 && isExternal(p.Technology, func() string { return adapterPath(p.TargetAdapter) }) {
			return true
		}
	}
	return false
}

func isExternal(tech uint32, adapter func() string) bool {
	switch tech {
	case techInternal, techLVDS, techDisplayPortEmbedded, techUDIEmbedded, techIndirectVirtual:
		return false
	case techMiracast:
		return true
	}
	// Virtual display drivers may claim any connector, HDMI included, but their
	// adapter is software-enumerated instead of sitting on a real bus.
	path := strings.ToUpper(adapter())
	return !strings.HasPrefix(path, `\\?\ROOT#`) && !strings.HasPrefix(path, `\\?\SWD#`)
}

func activePaths() []displayPath {
	// The layout can change between the two calls, hence the retry.
	for range 5 {
		var nPaths, nModes uint32
		if r, _, _ := procGetDisplayConfigBufferSizes.Call(qdcOnlyActivePaths, uintptr(unsafe.Pointer(&nPaths)), uintptr(unsafe.Pointer(&nModes))); r != 0 || nPaths == 0 || nModes == 0 {
			return nil
		}
		paths := make([]displayPath, nPaths)
		modes := make([]displayMode, nModes)
		r, _, _ := procQueryDisplayConfig.Call(
			qdcOnlyActivePaths,
			uintptr(unsafe.Pointer(&nPaths)), uintptr(unsafe.Pointer(&paths[0])),
			uintptr(unsafe.Pointer(&nModes)), uintptr(unsafe.Pointer(&modes[0])),
			0,
		)
		switch windows.Errno(r) {
		case 0:
			return paths[:nPaths]
		case windows.ERROR_INSUFFICIENT_BUFFER:
			continue
		}
		return nil
	}
	return nil
}

func adapterPath(adapter windows.LUID) string {
	n := adapterName{Type: deviceInfoGetAdapterName, Adapter: adapter}
	n.Size = uint32(unsafe.Sizeof(n))
	if r, _, _ := procDisplayConfigGetDeviceInfo.Call(uintptr(unsafe.Pointer(&n))); r != 0 {
		return ""
	}
	return windows.UTF16ToString(n.Path[:])
}
