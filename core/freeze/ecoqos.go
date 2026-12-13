package freeze

import (
	"fmt"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	processPowerThrottling               = 4
	processPowerThrottlingCurrentVersion = 1
	processPowerThrottlingExecutionSpeed = 0x1
	processSetInformation                = 0x0200
)

type processPowerThrottlingState struct {
	Version     uint32
	ControlMask uint32
	StateMask   uint32
}

var (
	kernel32              = windows.NewLazySystemDLL("kernel32.dll")
	setProcessInformation = kernel32.NewProc("SetProcessInformation")
)

// SetEcoQoS enables or disables Windows EcoQoS (execution speed power throttling)
// for the given PID via SetProcessInformation(ProcessPowerThrottling).
func SetEcoQoS(pid int, enable bool) error {
	h, err := windows.OpenProcess(processSetInformation, false, uint32(pid))
	if err != nil {
		return err
	}
	defer windows.CloseHandle(h)

	state := processPowerThrottlingState{
		Version:     processPowerThrottlingCurrentVersion,
		ControlMask: processPowerThrottlingExecutionSpeed,
	}
	if enable {
		state.StateMask = processPowerThrottlingExecutionSpeed
	}

	r, _, e := setProcessInformation.Call(
		uintptr(h),
		uintptr(processPowerThrottling),
		uintptr(unsafe.Pointer(&state)),
		unsafe.Sizeof(state),
	)
	if r == 0 {
		if e != nil && e != windows.Errno(0) {
			return e
		}
		return fmt.Errorf("SetProcessInformation(ProcessPowerThrottling) failed")
	}
	return nil
}
