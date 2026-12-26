package freeze

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	processPowerThrottling               = 4
	processPowerThrottlingCurrentVersion = 1
	processPowerThrottlingExecutionSpeed = 0x1
)

// Eco values: who decides whether a process runs in EcoQoS.
const (
	ecoDefault uint32 = iota // Windows decides
	ecoOff                   // forced to full speed
	ecoOn                    // forced to EcoQoS
)

// powerThrottlingState matches PROCESS_POWER_THROTTLING_STATE.
type powerThrottlingState struct {
	Version     uint32
	ControlMask uint32
	StateMask   uint32
}

var (
	kernel32              = windows.NewLazySystemDLL("kernel32.dll")
	getProcessInformation = kernel32.NewProc("GetProcessInformation")
	setProcessInformation = kernel32.NewProc("SetProcessInformation")
)

func readPowerThrottling(h windows.Handle) (powerThrottlingState, error) {
	s := powerThrottlingState{Version: processPowerThrottlingCurrentVersion}
	r, _, err := getProcessInformation.Call(uintptr(h), processPowerThrottling, uintptr(unsafe.Pointer(&s)), unsafe.Sizeof(s))
	if r == 0 {
		return powerThrottlingState{Version: processPowerThrottlingCurrentVersion}, err
	}
	return s, nil
}

func getEco(h windows.Handle) uint32 {
	s, err := readPowerThrottling(h)
	switch {
	case err != nil || s.ControlMask&processPowerThrottlingExecutionSpeed == 0:
		return ecoDefault
	case s.StateMask&processPowerThrottlingExecutionSpeed == 0:
		return ecoOff
	}
	return ecoOn
}

// setEco changes only the execution speed bit. Clearing it from ControlMask hands the
// choice back to Windows; ControlMask set with StateMask clear would force EcoQoS off for good.
func setEco(h windows.Handle, eco uint32) error {
	s, _ := readPowerThrottling(h) // the call replaces every bit, so keep the others
	s.ControlMask &^= processPowerThrottlingExecutionSpeed
	s.StateMask &^= processPowerThrottlingExecutionSpeed
	if eco == ecoOff || eco == ecoOn {
		s.ControlMask |= processPowerThrottlingExecutionSpeed
	}
	if eco == ecoOn {
		s.StateMask |= processPowerThrottlingExecutionSpeed
	}
	r, _, err := setProcessInformation.Call(uintptr(h), processPowerThrottling, uintptr(unsafe.Pointer(&s)), unsafe.Sizeof(s))
	if r == 0 {
		return err
	}
	return nil
}
