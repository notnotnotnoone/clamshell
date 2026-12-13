package state

import (
	"encoding/json"
	"os"
)

// File is .coma-state.json written BEFORE any freeze.
type File struct {
	OriginalPlan string `json:"originalPlan"`
	ComaPlan     string `json:"comaPlan"`
	Frozen       []int  `json:"frozen"`
	Throttled    []int  `json:"throttled,omitempty"`
	DaemonPID    int    `json:"daemonPid,omitempty"`
	Mode         string `json:"mode"`
	At           string `json:"at"`
}

// Write atomically via temp+rename.
func Write(path string, s File) error {
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// Read returns zero File when missing (thaw must still succeed).
func Read(path string) (File, error) {
	var s File
	b, err := os.ReadFile(path)
	if err != nil {
		return File{}, err
	}
	if err := json.Unmarshal(b, &s); err != nil {
		return File{}, err
	}
	return s, nil
}
