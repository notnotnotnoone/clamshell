package host

import (
	"context"
	"time"

	"clamshell/core/hotspot"
	"clamshell/core/netx"
	"clamshell/core/notify"
	"clamshell/core/proc"
	"clamshell/core/reaper"
)

const (
	probeTimeout = 4 * time.Second
	reapEvery    = 30 * time.Second
)

// Network says how to keep the agent online.
type Network struct {
	Hotspot, Webhook string
	WeakDbm          int
	LoopEvery        time.Duration
	HoldEvery        time.Duration
}

// HoldNetwork keeps the phone hotspot awake and moves to it when Wi-Fi dies, until ctx ends.
func HoldNetwork(ctx context.Context, n Network, log func(string, ...any)) {
	loop := hotspot.Loop{WeakDbm: n.WeakDbm}
	limiter := notify.New(10 * time.Minute)
	sample, hold := time.NewTicker(n.LoopEvery), time.NewTicker(n.HoldEvery)
	defer sample.Stop()
	defer hold.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-hold.C:
			netx.HoldPing(probeTimeout)
		case <-sample.C:
			if n.Hotspot == "" {
				continue
			}
			ssid, pct, _ := netx.SignalPct()
			alive := netx.Alive(probeTimeout)
			in := hotspot.Input{
				PingOK:    alive,
				SignalDbm: netx.PctToDbm(pct),
				OnHotspot: netx.SameSSID(ssid, n.Hotspot),
				HasNet:    alive || pct > 0,
			}
			do := loop.Step(time.Now(), in, func() (bool, error) { return netx.Visible(n.Hotspot) })
			if ctx.Err() != nil {
				return // thawed while looking: the user is back and picks the network
			}
			switch do {
			case hotspot.Connect:
				log("joining the hotspot: %v", netx.Connect(n.Hotspot))
			case hotspot.Notify:
				if n.Webhook != "" {
					sent, err := limiter.SendIfAllowed(time.Now(), n.Webhook, "TURN ON HOTSPOT: Wi-Fi is dying, needed in about 60s")
					log("asked for the hotspot: sent=%v err=%v", sent, err)
				}
			}
		}
	}
}

// Reap ends headless browsers that agents left behind, until ctx ends.
func Reap(ctx context.Context, selfPID int, threshold func() time.Duration, log func(string, ...any)) {
	r := reaper.New()
	t := time.NewTicker(reapEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			procs, err := proc.List()
			if err != nil {
				continue
			}
			for _, z := range r.Tick(time.Now(), reaper.Candidates(procs, selfPID), threshold()) {
				log("ending idle %s (%d): %v", z.Name, z.PID, reaper.KillTree(z.ID()))
			}
		}
	}
}
