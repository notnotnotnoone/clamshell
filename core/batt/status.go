package batt

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

// Status is battery percent + charging.
type Status struct {
	Percent   int
	Charging  bool
	NoBattery bool
}

type sysPowerStatus struct {
	ACLineStatus      byte
	BatteryFlag       byte
	BatteryLifePct    byte
	SystemStatusFlag  byte
	BatteryLifeTime   uint32
	BatteryFullLifeTm uint32
}

// Read via kernel32 GetSystemPowerStatus. No mutation.
func Read() (Status, error) {
	dll := windows.NewLazySystemDLL("kernel32.dll")
	fn := dll.NewProc("GetSystemPowerStatus")
	var s sysPowerStatus
	r, _, e := fn.Call(uintptr(unsafe.Pointer(&s)))
	if r == 0 {
		if e != nil {
			return Status{}, e
		}
		return Status{}, windows.Errno(1)
	}
	st := Status{Percent: int(s.BatteryLifePct)}
	if s.BatteryFlag == 128 || s.BatteryLifePct == 255 {
		st.NoBattery = true
		st.Percent = 100
	}
	st.Charging = s.ACLineStatus == 1
	return st, nil
}
