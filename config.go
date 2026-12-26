package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"clamshell/core/proc"
)

type Config struct {
	HotspotName     string   `json:"hotspotName"`
	DiscordWebhook  string   `json:"discordWebhook"`
	WeakDbm         int      `json:"weakDbm"`
	LoopSec         int      `json:"loopSec"`
	HoldPingSec     int      `json:"holdPingSec"`
	ZombieNormalSec int      `json:"zombieNormalSec"`
	ZombieDeepSec   int      `json:"zombieDeepSec"`
	BatteryDeep     int      `json:"batteryDeep"`
	BatteryCritical int      `json:"batteryCritical"`
	CPUComa         int      `json:"cpuComa"`
	CPUDeep         int      `json:"cpuDeep"`
	NeverFreeze     []string `json:"neverFreeze,omitempty"`
	AlwaysFreeze    []string `json:"alwaysFreeze,omitempty"`
}

func (c Config) rules() proc.Rules {
	return proc.Rules{NeverFreeze: c.NeverFreeze, AlwaysFreeze: c.AlwaysFreeze}
}

// normalize replaces missing values, and values that would crash or strand the host, with ones
// that work.
func (c *Config) normalize() {
	fix := func(v *int, def, lo, hi int) {
		if *v == 0 {
			*v = def
		}
		*v = min(max(*v, lo), hi)
	}
	fix(&c.WeakDbm, -70, -95, -40)
	fix(&c.LoopSec, 30, 5, 600)
	fix(&c.HoldPingSec, 80, 10, 600)
	fix(&c.ZombieNormalSec, 180, 30, 86400)
	fix(&c.ZombieDeepSec, 60, 30, 86400)
	fix(&c.BatteryCritical, 10, 3, 50)
	fix(&c.BatteryDeep, 20, 3, 90)
	c.BatteryDeep = max(c.BatteryDeep, c.BatteryCritical)
	fix(&c.CPUComa, 25, 5, 100)
	fix(&c.CPUDeep, 15, 5, 100)
}

func loadConfigFrom(path string) (Config, error) {
	var c Config
	b, err := os.ReadFile(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		err = nil
	case err == nil:
		// Notepad and PowerShell like to add a byte order mark.
		if err = json.Unmarshal(bytes.TrimPrefix(b, []byte("\xef\xbb\xbf")), &c); err != nil {
			err = fmt.Errorf("%s has a mistake, using defaults: %w", path, err)
			c = Config{}
		}
	}
	c.normalize()
	return c, err
}

func loadConfig() Config {
	adoptLegacyConfig(legacyConfigPath(), configPath())
	c, err := loadConfigFrom(configPath())
	if err != nil {
		configWarning(err)
	}
	return c
}

// adoptLegacyConfig copies the config from next to the program, once.
func adoptLegacyConfig(from, to string) {
	if _, err := os.Stat(to); !errors.Is(err, fs.ErrNotExist) {
		return
	}
	b, err := os.ReadFile(from)
	if err != nil || os.MkdirAll(filepath.Dir(to), 0o755) != nil {
		return
	}
	_ = writeFile(to, b)
}

func saveConfig(path string, c Config) error {
	if _, err := loadConfigFrom(path); err != nil {
		// Saving over a file with a typo would lose what the user wrote.
		_ = os.Rename(path, path+".bad")
	}
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return writeFile(path, b)
}

// writeFile replaces path in one step, so a reader never sees half a file.
func writeFile(path string, b []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(b)
	if err := errors.Join(err, f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}
