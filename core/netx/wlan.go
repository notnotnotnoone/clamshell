package netx

import (
	"encoding/hex"
	"encoding/xml"
	"errors"
	"io"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// ErrLocationDenied means Windows is hiding Wi-Fi details because Location access is off (Windows 11 24H2
// and later). It says nothing about whether a network is in range.
var ErrLocationDenied = errors.New("Windows hides Wi-Fi details: turn on Location services and allow desktop apps to use them")

// ErrNoWiFi means there is no usable Wi-Fi: no adapter, radio off, or the WLAN service is stopped.
var ErrNoWiFi = errors.New("no usable Wi-Fi adapter (missing, switched off, or WLAN service stopped)")

type adapter struct {
	guid      windows.GUID
	connected bool
}

type network struct {
	ssid string
	pct  int
}

type profile struct{ name, ssid string }

// wlan is one open session with the WLAN service. Tests fake it.
type wlan interface {
	adapters() ([]adapter, error)
	current(a adapter) (network, error)
	networks(a adapter) ([]network, error)
	bands(a adapter) map[string]string // SSID -> band of its strongest access point
	scan(a adapter) error
	profiles(a adapter) ([]profile, error)
	connect(a adapter, profileName string) error
	close()
}

var (
	wlanapi             = windows.NewLazySystemDLL("wlanapi.dll")
	procOpenHandle      = wlanapi.NewProc("WlanOpenHandle")
	procCloseHandle     = wlanapi.NewProc("WlanCloseHandle")
	procFreeMemory      = wlanapi.NewProc("WlanFreeMemory")
	procEnumInterfaces  = wlanapi.NewProc("WlanEnumInterfaces")
	procQueryInterface  = wlanapi.NewProc("WlanQueryInterface")
	procGetNetworks     = wlanapi.NewProc("WlanGetAvailableNetworkList")
	procGetBssList      = wlanapi.NewProc("WlanGetNetworkBssList")
	procScan            = wlanapi.NewProc("WlanScan")
	procGetProfileList  = wlanapi.NewProc("WlanGetProfileList")
	procGetProfile      = wlanapi.NewProc("WlanGetProfile")
	procConnect         = wlanapi.NewProc("WlanConnect")
	errRadioOff         = syscall.Errno(0x80342002) // ERROR_NDIS_DOT11_POWER_STATE_INVALID
	errRPCUnavailable   = syscall.Errno(1722)
	errRPCUnknownIface  = syscall.Errno(1717)
	errServiceNotActive = syscall.Errno(1062)
)

const (
	stateConnected         = 1 // wlan_interface_state_connected
	opCurrentConnection    = 7 // wlan_intf_opcode_current_connection
	bssTypeInfrastructure  = 1
	bssTypeAny             = 3
	connectionModeProfile  = 0
	errInvalidState        = syscall.Errno(5023) // not connected
	wlanClientVersionVista = 2
)

// The structs below mirror wlanapi.h; sizes are pinned by TestStructSizes.

type dot11SSID struct {
	length uint32
	bytes  [32]byte
}

func (s dot11SSID) String() string {
	n := min(int(s.length), len(s.bytes))
	// Hidden networks report an empty or all-zero name.
	return strings.ToValidUTF8(strings.Trim(string(s.bytes[:n]), "\x00"), "\uFFFD")
}

type interfaceInfo struct {
	guid        windows.GUID
	description [256]uint16
	state       uint32
}

type connectionAttributes struct {
	state, mode uint32
	profile     [256]uint16
	ssid        dot11SSID
	bssType     uint32
	bssid       [6]byte
	phyType     uint32
	phyIndex    uint32
	quality     uint32
	rxRate      uint32
	txRate      uint32
	security    [4]uint32
}

type availableNetwork struct {
	profile        [256]uint16
	ssid           dot11SSID
	bssType        uint32
	bssidCount     uint32
	connectable    uint32
	reason         uint32
	phyTypeCount   uint32
	phyTypes       [8]uint32
	morePhyTypes   uint32
	quality        uint32
	securityOn     uint32
	auth, cipher   uint32
	flags, reserve uint32
}

type bssEntry struct {
	ssid          dot11SSID
	phyID         uint32
	bssid         [6]byte
	bssType       uint32
	phyType       uint32
	rssi          int32
	quality       uint32
	inRegDomain   uint8
	beaconPeriod  uint16
	timestamp     uint64
	hostTimestamp uint64
	capability    uint16
	frequencyKHz  uint32
	rateCount     uint32
	rates         [126]uint16
	ieOffset      uint32
	ieSize        uint32
}

type profileInfo struct {
	name  [256]uint16
	flags uint32
}

type connectionParameters struct {
	mode    uint32
	profile *uint16
	ssid    *dot11SSID
	bssids  unsafe.Pointer
	bssType uint32
	flags   uint32
}

type session struct{ h windows.Handle }

func openWlan() (wlan, error) {
	// Windows N and Server can lack wlanapi.dll, and calling a missing proc panics.
	if wlanapi.Load() != nil {
		return nil, ErrNoWiFi
	}
	var version uint32
	var h windows.Handle
	r, _, _ := procOpenHandle.Call(wlanClientVersionVista, 0, uintptr(unsafe.Pointer(&version)), uintptr(unsafe.Pointer(&h)))
	if err := wlanErr(r); err != nil {
		return nil, err
	}
	return session{h}, nil
}

func wlanErr(r uintptr) error {
	switch e := syscall.Errno(uint32(r)); e {
	case 0:
		return nil
	case windows.ERROR_ACCESS_DENIED:
		return ErrLocationDenied
	case errServiceNotActive, errRadioOff, errRPCUnavailable, errRPCUnknownIface:
		return ErrNoWiFi
	default:
		return e
	}
}

func free(p unsafe.Pointer) {
	if p != nil {
		procFreeMemory.Call(uintptr(p))
	}
}

// items copies the array out of a WLAN list: two DWORDs of header, then the entries.
func items[T any](list unsafe.Pointer, count uint32) []T {
	if list == nil || count == 0 {
		return nil
	}
	return append([]T(nil), unsafe.Slice((*T)(unsafe.Add(list, 8)), count)...)
}

func (s session) close() { procCloseHandle.Call(uintptr(s.h), 0) }

func (s session) adapters() ([]adapter, error) {
	var list unsafe.Pointer
	r, _, _ := procEnumInterfaces.Call(uintptr(s.h), 0, uintptr(unsafe.Pointer(&list)))
	if err := wlanErr(r); err != nil {
		return nil, err
	}
	defer free(list)
	var out []adapter
	for _, i := range items[interfaceInfo](list, *(*uint32)(list)) {
		out = append(out, adapter{guid: i.guid, connected: i.state == stateConnected})
	}
	return out, nil
}

func (s session) current(a adapter) (network, error) {
	var size uint32
	var data unsafe.Pointer
	r, _, _ := procQueryInterface.Call(uintptr(s.h), uintptr(unsafe.Pointer(&a.guid)), opCurrentConnection, 0,
		uintptr(unsafe.Pointer(&size)), uintptr(unsafe.Pointer(&data)), 0)
	if syscall.Errno(r) == errInvalidState {
		return network{}, nil
	}
	if err := wlanErr(r); err != nil {
		return network{}, err
	}
	defer free(data)
	if uintptr(size) < unsafe.Sizeof(connectionAttributes{}) {
		return network{}, errors.New("unexpected WLAN connection data")
	}
	c := (*connectionAttributes)(data)
	return network{ssid: c.ssid.String(), pct: int(c.quality)}, nil
}

func (s session) networks(a adapter) ([]network, error) {
	var list unsafe.Pointer
	r, _, _ := procGetNetworks.Call(uintptr(s.h), uintptr(unsafe.Pointer(&a.guid)), 0, 0, uintptr(unsafe.Pointer(&list)))
	if err := wlanErr(r); err != nil {
		return nil, err
	}
	defer free(list)
	var out []network
	for _, n := range items[availableNetwork](list, *(*uint32)(list)) {
		out = append(out, network{ssid: n.ssid.String(), pct: int(n.quality)})
	}
	return out, nil
}

func (s session) bands(a adapter) map[string]string {
	var list unsafe.Pointer
	r, _, _ := procGetBssList.Call(uintptr(s.h), uintptr(unsafe.Pointer(&a.guid)), 0, bssTypeAny, 0, 0, uintptr(unsafe.Pointer(&list)))
	if wlanErr(r) != nil {
		return nil
	}
	defer free(list)
	out := map[string]string{}
	best := map[string]int32{}
	// Unlike the other lists, the count is the second DWORD here.
	for _, b := range items[bssEntry](list, *(*uint32)(unsafe.Add(list, 4))) {
		ssid := b.ssid.String()
		if rssi, seen := best[ssid]; !seen || b.rssi > rssi {
			best[ssid], out[ssid] = b.rssi, bandName(b.frequencyKHz)
		}
	}
	return out
}

func bandName(khz uint32) string {
	switch {
	case khz == 0:
		return ""
	case khz < 3_000_000:
		return "2.4 GHz"
	case khz < 5_925_000:
		return "5 GHz"
	default:
		return "6 GHz"
	}
}

func (s session) scan(a adapter) error {
	r, _, _ := procScan.Call(uintptr(s.h), uintptr(unsafe.Pointer(&a.guid)), 0, 0, 0)
	return wlanErr(r)
}

func (s session) profiles(a adapter) ([]profile, error) {
	var list unsafe.Pointer
	r, _, _ := procGetProfileList.Call(uintptr(s.h), uintptr(unsafe.Pointer(&a.guid)), 0, uintptr(unsafe.Pointer(&list)))
	if err := wlanErr(r); err != nil {
		return nil, err
	}
	defer free(list)
	var out []profile
	for _, p := range items[profileInfo](list, *(*uint32)(list)) {
		name := windows.UTF16ToString(p.name[:])
		out = append(out, profile{name: name, ssid: s.profileSSID(a, &p.name[0])})
	}
	return out, nil
}

// profileSSID returns "" when the profile cannot be read; callers then go by its name.
func (s session) profileSSID(a adapter, name *uint16) string {
	var text *uint16
	r, _, _ := procGetProfile.Call(uintptr(s.h), uintptr(unsafe.Pointer(&a.guid)), uintptr(unsafe.Pointer(name)), 0,
		uintptr(unsafe.Pointer(&text)), 0, 0)
	if r != 0 || text == nil {
		return ""
	}
	defer free(unsafe.Pointer(text))
	return ssidFromProfile(windows.UTF16PtrToString(text))
}

func ssidFromProfile(doc string) string {
	var p struct {
		SSIDs []struct {
			Hex  string `xml:"hex"`
			Name string `xml:"name"`
		} `xml:"SSIDConfig>SSID"`
	}
	d := xml.NewDecoder(strings.NewReader(doc))
	// The text is already decoded, whatever its header claims.
	d.CharsetReader = func(_ string, r io.Reader) (io.Reader, error) { return r, nil }
	if d.Decode(&p) != nil || len(p.SSIDs) == 0 {
		return ""
	}
	// hex holds the exact bytes; name can be missing or lossy.
	if b, err := hex.DecodeString(strings.TrimSpace(p.SSIDs[0].Hex)); err == nil && len(b) > 0 {
		return strings.ToValidUTF8(string(b), "\uFFFD")
	}
	return p.SSIDs[0].Name
}

func (s session) connect(a adapter, profileName string) error {
	name, err := windows.UTF16PtrFromString(profileName)
	if err != nil {
		return err
	}
	params := connectionParameters{mode: connectionModeProfile, profile: name, bssType: bssTypeInfrastructure}
	r, _, _ := procConnect.Call(uintptr(s.h), uintptr(unsafe.Pointer(&a.guid)), uintptr(unsafe.Pointer(&params)), 0)
	if syscall.Errno(r) == windows.ERROR_ACCESS_DENIED {
		return windows.ERROR_ACCESS_DENIED // a policy on this profile, not the Location gate
	}
	return wlanErr(r)
}
