package hotspot

// Input is one loop sample. Pure logic.
type Input struct {
	PingOK         bool
	SignalDbm      int  // e.g. -60 good, -80 dying
	OnHotspot      bool // currently connected to the configured hotspot
	HotspotVisible bool // configured hotspot SSID is visible in Wi-Fi scan
	HasNet         bool // any connectivity right now
}

// Decision from decider.
type Decision string

const (
	Silent  Decision = "silent"
	Connect Decision = "connect-hotspot"
	Notify  Decision = "notify-discord"
)

// Decide chooses whether to stay silent, connect/reconnect to the hotspot, or
// notify Discord to turn on the hotspot. WeakDbm default -70 (2 bars). Never
// notify on healthy Wi-Fi or when already on the hotspot.
func Decide(in Input, weakDbm int, pingFails int) Decision {
	if in.OnHotspot {
		if !in.PingOK && pingFails >= 2 {
			return Connect
		}
		return Silent
	}
	weak := in.SignalDbm < weakDbm
	failing := !in.PingOK && pingFails >= 2
	if !weak && !failing {
		return Silent
	}
	if in.HotspotVisible {
		return Connect
	}
	if in.HasNet {
		return Notify
	}
	return Silent
}
