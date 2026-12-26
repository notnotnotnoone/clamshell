package session

import (
	"strconv"
	"unsafe"

	"golang.org/x/sys/windows"
)

// bootID names this run of Windows, or returns "" when it is unknown.
//
// Windows moves its boot time along whenever the clock is set and adds every move to
// BootTimeBias, so the difference is the kernel start time and stays exact through clock
// changes, Modern Standby and hibernation. Now minus tick count would drift with each of them.
func bootID() string {
	var info struct { // SYSTEM_TIMEOFDAY_INFORMATION
		BootTime, CurrentTime, TimeZoneBias int64
		TimeZoneID, _                       uint32
		BootTimeBias, SleepTimeBias         int64
	}
	size := uint32(unsafe.Sizeof(info))
	if err := windows.NtQuerySystemInformation(windows.SystemTimeOfDayInformation, unsafe.Pointer(&info), size, &size); err != nil {
		return ""
	}
	return strconv.FormatInt(info.BootTime-info.BootTimeBias, 10)
}
