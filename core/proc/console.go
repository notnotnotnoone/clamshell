package proc

import (
	"encoding/binary"
	"os"
)

const subsystemConsole = 3

// isConsole reads the PE subsystem of an exe. An unreadable exe counts as console so
// that an unknown program is left running.
func isConsole(path string) bool {
	sub, err := peSubsystem(path)
	return err != nil || sub == subsystemConsole
}

func peSubsystem(path string) (uint16, error) {
	f, err := os.Open(path)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	var b [4]byte
	if _, err := f.ReadAt(b[:2], 0); err != nil {
		return 0, err
	}
	if string(b[:2]) != "MZ" {
		return 0, os.ErrInvalid
	}
	if _, err := f.ReadAt(b[:], 0x3c); err != nil {
		return 0, err
	}
	pe := int64(binary.LittleEndian.Uint32(b[:]))
	if _, err := f.ReadAt(b[:], pe); err != nil {
		return 0, err
	}
	if string(b[:]) != "PE\x00\x00" {
		return 0, os.ErrInvalid
	}
	// 4 signature + 20 file header + 68, the same offset in PE32 and PE32+.
	if _, err := f.ReadAt(b[:2], pe+4+20+68); err != nil {
		return 0, err
	}
	return binary.LittleEndian.Uint16(b[:2]), nil
}
