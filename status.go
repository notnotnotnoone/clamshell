package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"clamshell/core/autostart"
	"clamshell/core/batt"
	"clamshell/core/freeze"
	"clamshell/core/hotspot"
	"clamshell/core/netx"
	"clamshell/core/proc"
	"clamshell/core/reaper"
	"clamshell/core/session"
	"clamshell/core/state"
)

// Status is what agents read. Field names and the values of mode and hotspot are a contract.
type Status struct {
	Mode    string `json:"mode"` // normal | coma | deep-coma
	Battery int    `json:"battery"`
	Frozen  int    `json:"frozen"`
	Slowed  int    `json:"slowed"`
	CPUCap  int    `json:"cpuCap"` // percent, 100 when not capped
	Hotspot string `json:"hotspot"` // ok | weak | missing | off | unknown
	Why     string `json:"why"`
}

func readStatus() Status {
	c := loadConfig()
	f, active := newEngine(statePath()).Current()
	pct, _, ok := batt.Quick()
	if !ok {
		pct = -1
	}
	st := buildStatus(f, active, pct, hotspotHealth(c), autoEnabled())
	st.CPUCap = 100
	if active {
		switch f.Mode {
		case session.ModeComa:
			st.CPUCap = c.CPUComa
		case session.ModeDeep:
			st.CPUCap = c.CPUDeep
		}
	}
	if !active && autoEnabled() && !autostart.HostRunning() {
		st.Why = "awake; Auto is on but its helper is not running, run `coma on` to repair it"
	}
	return st
}

func buildStatus(f state.File, active bool, battery int, hotspot string, auto bool) Status {
	st := Status{Mode: "normal", Battery: battery, Hotspot: hotspot, CPUCap: 100}
	switch {
	case !active && auto:
		st.Why = "awake; Auto is on, closing the lid on battery enters Coma while an agent runs"
	case !active:
		st.Why = "awake; Auto is off, run `coma on` to make closing the lid enter Coma"
	default:
		st.Mode = f.Mode
		st.Frozen = len(f.Frozen)
		st.Slowed = len(f.Throttled)
		st.Why = fmt.Sprintf("in Coma%s: %d apps frozen, %d slowed", since(f.At), len(f.Frozen), len(f.Throttled))
		if f.Mode == session.ModeDeep {
			st.Why = "low battery: text-only work, close browsers within 60s or they are ended"
		}
	}
	return st
}

func since(at string) string {
	t, err := time.Parse(time.RFC3339, at)
	if err != nil {
		return ""
	}
	return " since " + t.Local().Format("15:04")
}

// hotspotHealth answers from what Windows already knows, but before saying "missing" it asks for a fresh
// scan: the cached list lags behind a hotspot that just came into range.
func hotspotHealth(c Config) string {
	if c.HotspotName == "" {
		return "off"
	}
	ssid, pct, err := netx.SignalPct()
	if err != nil && !errors.Is(err, netx.ErrNoWiFi) {
		return "unknown"
	}
	if netx.SameSSID(ssid, c.HotspotName) {
		return hotspot.Health(c.HotspotName, ssid, pct, false, c.WeakDbm)
	}
	visible, err := netx.Visible(c.HotspotName)
	if err != nil && !errors.Is(err, netx.ErrNoWiFi) {
		return "unknown" // notably ErrLocationDenied: not knowing is not the same as missing
	}
	return hotspot.Health(c.HotspotName, ssid, pct, visible, c.WeakDbm)
}

func cmdStatus(out io.Writer, jsonOut bool) int {
	healLeftovers()
	ensureAutoHost() // agents ask after every task, so a dead helper is soon back
	st := readStatus()
	if jsonOut {
		b, _ := json.MarshalIndent(st, "", "  ")
		fmt.Fprintln(out, string(b))
		return 0
	}
	hotspot := st.Hotspot
	if hotspot == "off" {
		hotspot = "not set up"
	}
	battery := "unknown"
	if st.Battery >= 0 {
		battery = fmt.Sprintf("%d%%", st.Battery)
	}
	fmt.Fprintf(out, "mode     %s\nbattery  %s\nfrozen   %d\nhotspot  %s\n", st.Mode, battery, st.Frozen, hotspot)
	if st.CPUCap > 0 && st.CPUCap < 100 {
		fmt.Fprintf(out, "cpu      capped at %d%% (%d slowed)\n", st.CPUCap, st.Slowed)
	}
	fmt.Fprintln(out, st.Why)
	return 0
}

// stopOldDaemon ends the resident process of a version before Auto. It would keep writing its own
// CPU cap to whatever plan is active.
func stopOldDaemon(pid int) {
	procs, err := proc.List()
	if err != nil {
		return
	}
	for _, p := range procs {
		if p.PID == pid && pid != os.Getpid() && strings.EqualFold(p.Name, "coma.exe") {
			_ = reaper.KillTree(freeze.ProcID{PID: p.PID, Created: p.Created})
		}
	}
}

// healLeftovers undoes a session whose host died. It costs two file checks on a healthy machine.
func healLeftovers() {
	for _, path := range []string{statePath(), legacyStatePath()} {
		if _, err := os.Stat(path); err != nil {
			continue
		}
		e := newEngine(path)
		f, active := e.Current()
		if active {
			continue
		}
		if path == legacyStatePath() {
			stopOldDaemon(f.Host.PID)
		}
		if _, err := e.Recover(); err != nil {
			logf("clean up %s: %v", path, err)
		}
	}
}
