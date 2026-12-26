package main

import (
	"os"
	"path/filepath"
)

// dataDir holds everything coma remembers. It does not depend on where coma.exe is or which
// folder it runs from, so every copy sees the same session.
func dataDir() string {
	if d := os.Getenv("COMA_HOME"); d != "" {
		return d
	}
	if d := os.Getenv("LOCALAPPDATA"); d != "" {
		return filepath.Join(d, "Clamshell")
	}
	return besideExe("Clamshell")
}

func dataPath(name string) string { return filepath.Join(dataDir(), name) }

func statePath() string  { return dataPath("state.json") }
func configPath() string { return dataPath("config.json") }

// Versions before Auto kept these next to the program.
func legacyStatePath() string  { return besideExe(".coma-state.json") }
func legacyConfigPath() string { return besideExe("config.json") }

func besideExe(name string) string {
	exe, err := os.Executable()
	if err != nil {
		return name
	}
	return filepath.Join(filepath.Dir(exe), name)
}
