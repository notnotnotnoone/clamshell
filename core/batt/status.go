package batt

import (
	"fmt"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Status is battery percent, charging state, wattage, capacity, health, and remaining time.
type Status struct {
	Percent      int
	Charging     bool
	Discharging  bool
	ACOnline     bool
	NoBattery    bool
	RemainingSec int     // -1 when unknown or charging/AC
	RemainingWh  float64 // 0 when unknown
	FullChargeWh float64 // 0 when unknown
	DesignWh     float64 // 0 when unknown
	RateWatts    float64 // positive = charging, negative = discharging
	HealthPct    int     // -1 when unknown
	CycleCount   int     // -1 when unknown
}

type sysPowerStatus struct {
	ACLineStatus      byte
	BatteryFlag       byte
	BatteryLifePct    byte
	SystemStatusFlag  byte
	BatteryLifeTime   uint32
	BatteryFullLifeTm uint32
}

type systemBatteryState struct {
	AcOnLine          byte
	BatteryPresent    byte
	Charging          byte
	Discharging       byte
	Spare1            [3]byte
	Tag               byte
	MaxCapacity       uint32
	RemainingCapacity uint32
	Rate              int32
	EstimatedTime     uint32
	DefaultAlert1     uint32
	DefaultAlert2     uint32
}

type batteryQueryInfo struct {
	BatteryTag       uint32
	InformationLevel uint32
	AtRate           int32
}

type batteryInformation struct {
	Capabilities        uint32
	Technology          byte
	Reserved            [3]byte
	Chemistry           [4]byte
	DesignedCapacity    uint32
	FullChargedCapacity uint32
	DefaultAlert1       uint32
	DefaultAlert2       uint32
	CriticalBias        uint32
	CycleCount          uint32
}

const (
	unknownBatteryVal = 0xFFFFFFFF
	unknownRate       = int32(-0x80000000)

	sysBatteryStateInfoLevel = 5
	digcfPresent             = 0x02
	digcfDeviceInterface     = 0x10
	ioctlBatteryQueryTag     = 0x00294040
	ioctlBatteryQueryInfo    = 0x00294044
)

var guidDeviceBattery = windows.GUID{
	Data1: 0x72631e54,
	Data2: 0x78a4,
	Data3: 0x11d0,
	Data4: [8]byte{0xbc, 0xf7, 0x00, 0xaa, 0x00, 0xb7, 0xb3, 0x2a},
}

const (
	batteryFlagNone    = 128
	batteryFlagUnknown = 255
	percentUnknown     = 255
	acOffline          = 0
	acOnline           = 1
	acUnknown          = 255
)

var procGetSystemPowerStatus = windows.NewLazySystemDLL("kernel32.dll").NewProc("GetSystemPowerStatus")

func powerStatus() (sysPowerStatus, error) {
	var s sysPowerStatus
	if r, _, err := procGetSystemPowerStatus.Call(uintptr(unsafe.Pointer(&s))); r == 0 {
		return s, err
	}
	return s, nil
}

func (s sysPowerStatus) noBattery() bool {
	return s.BatteryFlag != batteryFlagUnknown && s.BatteryFlag&batteryFlagNone != 0
}

// Quick reads only the battery percent and the power source, cheap enough to
// poll. ok is false when there is no battery or Windows does not know; the
// other values then fall back to the harmless guess, a full battery on AC.
func Quick() (percent int, onAC bool, ok bool) {
	s, err := powerStatus()
	if err != nil {
		return 100, true, false
	}
	return s.quick()
}

// Saver reports whether Windows Energy Saver / Battery Saver is active.
func Saver() bool {
	s, err := powerStatus()
	return err == nil && s.SystemStatusFlag != 0
}

func (s sysPowerStatus) quick() (percent int, onAC bool, ok bool) {
	if s.noBattery() {
		return 100, true, false
	}
	percent, ok = 100, true
	if s.BatteryLifePct <= 100 {
		percent = int(s.BatteryLifePct)
	} else {
		ok = false
	}
	if s.ACLineStatus != acOffline && s.ACLineStatus != acOnline {
		ok = false
	}
	return percent, s.ACLineStatus != acOffline, ok
}

// Read via kernel32 GetSystemPowerStatus + powrprof SystemBatteryState + battery IOCTL. No mutation.
func Read() (Status, error) {
	s, err := powerStatus()
	if err != nil {
		return Status{}, err
	}
	sbs, sbsOK := readSystemBatteryState()
	st := baseStatus(s, sbs, sbsOK)
	if !st.NoBattery && s.BatteryLifeTime != unknownBatteryVal && s.BatteryLifeTime > 0 && !st.Charging {
		st.RemainingSec = int(s.BatteryLifeTime)
	}

	if !st.NoBattery {
		if sbsOK {
			if sbs.AcOnLine != 0 {
				st.ACOnline = true
			}
			if sbs.Charging != 0 {
				st.Charging = true
			}
			if sbs.Discharging != 0 {
				st.Discharging = true
			}
			if sbs.MaxCapacity > 0 && sbs.MaxCapacity != unknownBatteryVal {
				st.FullChargeWh = float64(sbs.MaxCapacity) / 1000.0
			}
			if sbs.RemainingCapacity != unknownBatteryVal {
				st.RemainingWh = float64(sbs.RemainingCapacity) / 1000.0
			}
			if sbs.Rate != unknownRate {
				st.RateWatts = float64(sbs.Rate) / 1000.0
			}
			if st.RemainingSec < 0 && sbs.EstimatedTime != unknownBatteryVal && sbs.EstimatedTime > 0 && !st.Charging {
				st.RemainingSec = int(sbs.EstimatedTime)
			}
			if st.RemainingSec < 0 && st.Discharging && st.RateWatts < -0.1 && st.RemainingWh > 0 {
				st.RemainingSec = int((st.RemainingWh / (-st.RateWatts)) * 3600.0)
			}
		}

		if info, ok := readBatteryStaticInfo(); ok {
			if info.DesignedCapacity > 0 && info.DesignedCapacity != unknownBatteryVal {
				st.DesignWh = float64(info.DesignedCapacity) / 1000.0
			}
			if st.FullChargeWh <= 0 && info.FullChargedCapacity > 0 && info.FullChargedCapacity != unknownBatteryVal {
				st.FullChargeWh = float64(info.FullChargedCapacity) / 1000.0
			}
			if st.DesignWh > 0 && st.FullChargeWh > 0 {
				st.HealthPct = int((st.FullChargeWh * 100.0 / st.DesignWh) + 0.5)
			}
			if info.CycleCount > 0 {
				st.CycleCount = int(info.CycleCount)
			}
		}
	}

	return st, nil
}

// baseStatus settles presence, percent and power source, falling back to the
// battery driver's own numbers for whatever GetSystemPowerStatus does not know.
func baseStatus(s sysPowerStatus, sbs systemBatteryState, sbsOK bool) Status {
	st := Status{Percent: 100, RemainingSec: -1, HealthPct: -1, CycleCount: -1}
	st.NoBattery = s.noBattery() || (s.BatteryFlag == batteryFlagUnknown && s.BatteryLifePct == percentUnknown && !sbsOK)
	if st.NoBattery {
		st.ACOnline = true
		return st
	}
	switch {
	case s.BatteryLifePct <= 100:
		st.Percent = int(s.BatteryLifePct)
	case sbsOK && sbs.MaxCapacity > 0 && sbs.MaxCapacity != unknownBatteryVal && sbs.RemainingCapacity != unknownBatteryVal:
		st.Percent = min(100, int(uint64(sbs.RemainingCapacity)*100/uint64(sbs.MaxCapacity)))
	}
	st.ACOnline = s.ACLineStatus == acOnline || (s.ACLineStatus == acUnknown && sbsOK && sbs.AcOnLine != 0)
	st.Charging = st.ACOnline
	return st
}

func readSystemBatteryState() (systemBatteryState, bool) {
	powrprof := windows.NewLazySystemDLL("powrprof.dll")
	proc := powrprof.NewProc("CallNtPowerInformation")
	var sbs systemBatteryState
	r, _, _ := proc.Call(
		uintptr(sysBatteryStateInfoLevel),
		0,
		0,
		uintptr(unsafe.Pointer(&sbs)),
		uintptr(unsafe.Sizeof(sbs)),
	)
	if r != 0 || sbs.BatteryPresent == 0 {
		return systemBatteryState{}, false
	}
	return sbs, true
}

func readBatteryStaticInfo() (batteryInformation, bool) {
	setupapi := windows.NewLazySystemDLL("setupapi.dll")
	getClassDevs := setupapi.NewProc("SetupDiGetClassDevsW")
	enumIfaces := setupapi.NewProc("SetupDiEnumDeviceInterfaces")
	getDetail := setupapi.NewProc("SetupDiGetDeviceInterfaceDetailW")
	destroyList := setupapi.NewProc("SetupDiDestroyDeviceInfoList")

	hDevInfo, _, _ := getClassDevs.Call(
		uintptr(unsafe.Pointer(&guidDeviceBattery)),
		0,
		0,
		uintptr(digcfPresent|digcfDeviceInterface),
	)
	if hDevInfo == 0 || hDevInfo == ^uintptr(0) {
		return batteryInformation{}, false
	}
	defer destroyList.Call(hDevInfo)

	type spDeviceInterfaceData struct {
		cbSize             uint32
		interfaceClassGuid windows.GUID
		flags              uint32
		reserved           uintptr
	}

	var ifData spDeviceInterfaceData
	ifData.cbSize = uint32(unsafe.Sizeof(ifData))
	ok, _, _ := enumIfaces.Call(
		hDevInfo,
		0,
		uintptr(unsafe.Pointer(&guidDeviceBattery)),
		0,
		uintptr(unsafe.Pointer(&ifData)),
	)
	if ok == 0 {
		return batteryInformation{}, false
	}

	var reqSize uint32
	_, _, _ = getDetail.Call(
		hDevInfo,
		uintptr(unsafe.Pointer(&ifData)),
		0,
		0,
		uintptr(unsafe.Pointer(&reqSize)),
		0,
	)
	if reqSize <= 4 || reqSize > 4096 {
		return batteryInformation{}, false
	}

	buf := make([]byte, reqSize)
	// SP_DEVICE_INTERFACE_DETAIL_DATA_W.cbSize is 8 on 64-bit Windows, 6 on 32-bit.
	cbSize := uint32(8)
	if unsafe.Sizeof(uintptr(0)) == 4 {
		cbSize = 6
	}
	*(*uint32)(unsafe.Pointer(&buf[0])) = cbSize
	ok2, _, _ := getDetail.Call(
		hDevInfo,
		uintptr(unsafe.Pointer(&ifData)),
		uintptr(unsafe.Pointer(&buf[0])),
		uintptr(reqSize),
		0,
		0,
	)
	if ok2 == 0 {
		return batteryInformation{}, false
	}

	devPath := windows.UTF16PtrToString((*uint16)(unsafe.Pointer(&buf[4])))
	pathPtr, err := windows.UTF16PtrFromString(devPath)
	if err != nil {
		return batteryInformation{}, false
	}
	hBat, err := windows.CreateFile(
		pathPtr,
		windows.GENERIC_READ|windows.GENERIC_WRITE,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE,
		nil,
		windows.OPEN_EXISTING,
		windows.FILE_ATTRIBUTE_NORMAL,
		0,
	)
	if err != nil {
		return batteryInformation{}, false
	}
	defer windows.CloseHandle(hBat)

	var waitTimeout uint32
	var tag uint32
	var bytesReturned uint32
	err = windows.DeviceIoControl(
		hBat,
		ioctlBatteryQueryTag,
		(*byte)(unsafe.Pointer(&waitTimeout)),
		uint32(unsafe.Sizeof(waitTimeout)),
		(*byte)(unsafe.Pointer(&tag)),
		uint32(unsafe.Sizeof(tag)),
		&bytesReturned,
		nil,
	)
	if err != nil || tag == 0 {
		return batteryInformation{}, false
	}

	q := batteryQueryInfo{BatteryTag: tag, InformationLevel: 0}
	var bi batteryInformation
	err = windows.DeviceIoControl(
		hBat,
		ioctlBatteryQueryInfo,
		(*byte)(unsafe.Pointer(&q)),
		uint32(unsafe.Sizeof(q)),
		(*byte)(unsafe.Pointer(&bi)),
		uint32(unsafe.Sizeof(bi)),
		&bytesReturned,
		nil,
	)
	if err != nil {
		return batteryInformation{}, false
	}
	return bi, true
}

// FormatRemaining returns a compact human-readable remaining time like "3h 42m", "48m", "charging", or "—".
func FormatRemaining(sec int, charging, noBattery bool) string {
	if noBattery {
		return "AC"
	}
	if charging {
		return "charging"
	}
	if sec <= 0 {
		return "—"
	}
	d := time.Duration(sec) * time.Second
	h := int(d / time.Hour)
	m := int((d % time.Hour) / time.Minute)
	if h > 0 {
		return fmt.Sprintf("%dh %02dm", h, m)
	}
	if m < 1 {
		m = 1
	}
	return fmt.Sprintf("%dm", m)
}
