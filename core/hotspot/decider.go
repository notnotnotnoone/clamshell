// Package hotspot decides when to move from dying Wi-Fi to the phone hotspot.
package hotspot

import (
	"errors"
	"strings"
	"time"

	"clamshell/core/netx"
)

// Input is one loop sample. Pure logic.
type Input struct {
	PingOK         bool
	SignalDbm      int  // e.g. -60 good, -80 dying, -100 no Wi-Fi link (PctToDbm(0))
	OnHotspot      bool // currently connected to the configured hotspot
	HotspotVisible bool // configured hotspot SSID is visible in Wi-Fi scan
	ScanBlocked    bool // Windows hides scan results, so HotspotVisible means nothing
	HasNet         bool // any connectivity right now
}

// Decision from decider.
type Decision string

const (
	Silent  Decision = "silent"
	Connect Decision = "connect-hotspot"
	Notify  Decision = "notify-discord"
)

const noLinkDbm = -100

// weak ignores a missing Wi-Fi link: on ethernet there is no signal to be weak.
func (in Input) weak(weakDbm int) bool {
	return in.SignalDbm > noLinkDbm && in.SignalDbm < weakDbm
}

// Decide chooses whether to stay silent, connect/reconnect to the hotspot, or ask the user to turn it on.
// It never acts on healthy Wi-Fi or a healthy hotspot. Use Loop for repeated samples.
func Decide(in Input, weakDbm int, pingFails int) Decision {
	failing := !in.PingOK && pingFails >= 2
	switch {
	case in.OnHotspot && failing:
		return Connect
	case in.OnHotspot, !failing && !in.weak(weakDbm):
		return Silent
	case in.HotspotVisible, in.ScanBlocked && failing: // blind, but there is no connection to lose
		return Connect
	case in.HasNet:
		return Notify
	}
	return Silent
}

// Loop applies Decide to a stream of samples without flapping: a weak signal must last two samples, and
// connection attempts back off from 2 to 15 minutes even when they seem to work, because Windows may switch
// straight back to the weak network.
type Loop struct {
	WeakDbm int

	pingFails, weakRuns, tries int
	lastTry                    time.Time
}

const (
	firstRetry = 2 * time.Minute
	maxRetry   = 15 * time.Minute
	forgetTry  = 20 * time.Minute // longer than maxRetry, so only a quiet spell resets the back-off
)

// Step takes one sample. look reports whether the hotspot is in range (pass netx.Visible); it can take
// seconds, so it is only called when the answer matters, and its result fills in the scan fields of in.
func (l *Loop) Step(now time.Time, in Input, look func() (bool, error)) Decision {
	l.pingFails++
	if in.PingOK {
		l.pingFails = 0
	}
	l.weakRuns++
	if !in.weak(l.WeakDbm) {
		l.weakRuns = 0
	}
	if l.pingFails < 2 && (in.OnHotspot || l.weakRuns < 2) {
		return Silent
	}

	if l.tries > 0 {
		since := now.Sub(l.lastTry)
		if since < min(firstRetry<<(l.tries-1), maxRetry) {
			return Silent
		}
		if since > forgetTry {
			l.tries = 0
		}
	}
	if !in.OnHotspot {
		visible, err := look()
		in.HotspotVisible = visible
		in.ScanBlocked = errors.Is(err, netx.ErrLocationDenied)
	}
	d := Decide(in, l.WeakDbm, l.pingFails)
	if d == Connect {
		l.lastTry = now
		l.tries = min(l.tries+1, 5) // capped so the shift above cannot overflow
		l.pingFails, l.weakRuns = 0, 0
	}
	return d
}

// Health sums up the hotspot for status output:
//
//	off     no hotspot is configured
//	ok      connected to it with a good signal, or it is in range and ready to take over
//	weak    connected to it with a poor signal
//	missing not in range
//
// It describes the hotspot, not the current Wi-Fi, because "missing" is what the user can act on. When a
// scan fails with netx.ErrLocationDenied the caller does not know visible and should not report "missing".
func Health(target, ssid string, pct int, visible bool, weakDbm int) string {
	switch {
	case strings.TrimSpace(target) == "":
		return "off"
	case netx.SameSSID(target, ssid):
		if netx.PctToDbm(pct) < weakDbm {
			return "weak"
		}
		return "ok"
	case visible:
		return "ok"
	}
	return "missing"
}
