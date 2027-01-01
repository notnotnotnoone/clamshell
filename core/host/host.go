// Package host is the one long-lived process that owns Coma. It turns lid, power and command events
// into enter, thaw and sleep, and is the only place that does so.
package host

import (
	"context"
	"errors"
	"sync/atomic"
	"time"

	"clamshell/core/auto"
	"clamshell/core/lid"
	"clamshell/core/session"
	"clamshell/core/state"
)

const (
	tickEvery       = 5 * time.Second
	agentsFresh     = 15 * time.Second // listing processes costs too much to do on every tick
	healEvery       = time.Minute
	noAgentGrace    = 5 * time.Minute // agents restart themselves, so one missing look proves nothing
	endingPause     = time.Minute     // another app can cancel a shutdown, so the host stays but sits still
	deepRecoverPc   = 3               // a gauge hovering at the threshold must not flap
	displayGuardPct = 5               // get the display hold in place before Windows hits Energy Saver
)

// Session is core/session.Engine.
type Session interface {
	Enter(cpuMax int, trigger string) (session.Report, error)
	Thaw() (session.Report, error)
	Recover() (bool, error)
	SetDeep(deep bool, cpuMax int) error
	Current() (state.File, bool)
}

// LidHold is core/auto.Armer.
type LidHold interface {
	Sync(want bool) error
	Disarm() error
	Held() (auto.Armed, bool)
}

// Settings are read again on every use, so an edited config applies without a restart.
type Settings struct {
	CPUComa, CPUDeep, BatteryDeep, BatteryCritical int
}

// Host runs the loop. All fields except the request channels are required.
type Host struct {
	Session  Session
	Hold     LidHold
	Settings func() Settings
	Auto     func() bool // is Auto turned on right now

	Lid     <-chan lid.Event
	LidOpen func() (open, known bool)
	Ack     func()

	EnterReq, ThawReq, StopReq, ReloadReq <-chan struct{}

	// TakeRequest takes the waiting enter request, if a thaw has not cancelled it. EnterReq only
	// says that there may be one.
	TakeRequest func() (offline, ok bool)

	Battery        func() (pct int, onAC, ok bool)
	External       func() bool
	Agents         func() (bool, error)
	KeepAwake      func(on bool)
	KeepDisplay    func(on bool) error // optional: hold the display on at low battery on Modern Standby
	Saver          func() bool         // optional: Windows Energy Saver / Battery Saver is active
	RecoverOnLogin func(on bool)       // cover a reboot while in Coma
	PowerDown      func(critical bool, lidAction uint32)
	Background     func(ctx context.Context, offline bool, deep func() bool) // hotspot and reaper, until ctx ends
	EnterResult    func(err error)                                           // answers the requests taken so far
	Log            func(format string, args ...any)

	now  func() time.Time
	tick <-chan time.Time

	policy   auto.Policy
	aborted  atomic.Bool
	deep     atomic.Bool
	entering bool
	entered  chan enterDone
	inComa   bool // a session this host started and has not seen end
	halfThaw bool // something could not be undone yet; stay until it is
	byHand   bool
	offline  bool
	resting  bool // put to sleep for lack of agents; stay out of the way until the lid moves
	stopBg   context.CancelFunc

	agents       bool
	agentsAt     time.Time
	noAgentSince time.Time
	healedAt     time.Time
	quietUntil   time.Time
	displayOn    bool
}

type enterDone struct {
	rep session.Report
	err error
}

// Aborted is for session.Engine.Abort: it stops an Enter whose thaw came before it took its first step.
func (h *Host) Aborted() bool { return h.aborted.Load() }

// Run serves until Auto is off and nothing is left to do, or until it is told to stop.
func (h *Host) Run() {
	if h.now == nil {
		h.now = time.Now
	}
	if h.tick == nil {
		t := time.NewTicker(tickEvery)
		defer t.Stop()
		h.tick = t.C
	}
	h.entered = make(chan enterDone, 1)

	h.heal()
	if offline, ok := h.TakeRequest(); ok {
		h.enterByHand(offline)
	} else {
		h.step(auto.TriggerStart)
	}

	for h.entering || h.inComa || h.halfThaw || h.Auto() {
		select {
		case ev, ok := <-h.Lid:
			if !ok {
				h.Log("lid watcher stopped")
				h.Lid = nil
				continue
			}
			h.lidEvent(ev)
		case <-h.ThawReq:
			h.Log("thaw requested")
			h.step(auto.TriggerHandThaw)
		case <-h.EnterReq:
			if offline, ok := h.TakeRequest(); ok {
				h.enterByHand(offline)
			}
		case <-h.ReloadReq:
			h.step(auto.TriggerTick)
		case <-h.StopReq:
			h.Log("stop requested")
			h.shutDown()
			return
		case done := <-h.entered:
			h.finishEnter(done)
		case <-h.tick:
			h.onTick()
		}
	}
	h.shutDown()
}

// shutDown leaves nothing of ours behind.
func (h *Host) shutDown() {
	h.thaw("host stops")
	if h.entering {
		if done := <-h.entered; done.err == nil {
			h.thaw("host stops")
		}
		h.entering = false
	}
	if err := h.Hold.Disarm(); err != nil {
		h.Log("give back lid action: %v", err)
	}
}

func (h *Host) lidEvent(ev lid.Event) {
	h.Log("event: %s initial=%v", ev.Kind, ev.Initial)
	switch ev.Kind {
	case lid.LidClosed, lid.LidOpened:
		h.resting = false
		trigger := auto.TriggerLidClosed
		if ev.Kind == lid.LidOpened {
			trigger = auto.TriggerLidOpened
		}
		if ev.Initial {
			trigger = auto.TriggerStart
		}
		h.step(trigger)
	case lid.UserBack:
		h.resting = false
		h.step(auto.TriggerUserBack)
	case lid.PowerSource:
		h.step(auto.TriggerPower)
	case lid.Resumed:
		h.step(auto.TriggerResumed)
	case lid.SessionEnding:
		h.quietUntil = h.now().Add(endingPause)
		h.shutDown()
		h.Ack() // Windows may end the process right here
	}
}

func (h *Host) onTick() {
	if h.inComa && !h.entering {
		if _, active := h.Session.Current(); !active {
			h.Log("Coma was thawed by another process")
			h.step(auto.TriggerHandThaw)
			return
		}
	}
	h.step(auto.TriggerTick)
	if h.inComa && !h.entering {
		h.followBattery()
		h.restWithoutAgent()
	} else if !h.entering && (h.halfThaw || h.now().Sub(h.healedAt) >= healEvery) {
		h.heal()
	}
}

// heal finishes a thaw that could not complete, whoever started it. Only for when not in Coma.
func (h *Host) heal() {
	h.healedAt = h.now()
	var healed bool
	var err error
	if _, active := h.Session.Current(); active {
		// A record that could not be removed names this very host, so Recover would trust it.
		_, err = h.Session.Thaw()
		healed = err == nil
	} else {
		healed, err = h.Session.Recover()
	}
	if err != nil {
		h.Log("recover: %v", err)
		h.halfThaw = true
		return
	}
	if healed || h.halfThaw {
		h.Log("cleaned up after an earlier session")
		h.RecoverOnLogin(false)
	}
	h.halfThaw = false
}

// step reads the facts, asks the policy, and acts on the answer.
func (h *Host) step(trigger string) {
	open, known := h.LidOpen()
	pct, onAC, ok := h.Battery()
	if !ok {
		pct, onAC = -1, true
	}
	held, armed := h.Hold.Held()
	in := auto.Input{
		LidOpen: open, LidKnown: known,
		OnAC: onAC, ExternalDisplay: h.External(), AgentRunning: h.agentRunning(trigger),
		InComa: h.inComa || h.entering, Armed: armed,
		Trigger: trigger, Battery: pct, Critical: h.Settings().BatteryCritical,
	}
	d := h.policy.Step(in)
	switch {
	case !h.Auto():
		d.NoEnter = "Auto is off"
	case h.resting:
		d.NoEnter = "resting until the lid moves, no agent was left"
	case h.now().Before(h.quietUntil):
		d.NoEnter = "Windows is signing out or shutting down"
	case h.entering:
		d.NoEnter = "already entering"
	}
	if !h.Auto() || h.resting || h.now().Before(h.quietUntil) {
		d.Arm, d.Enter = false, false
		d.Sleep = d.Sleep && in.InComa // a flat battery matters in any mode
	}
	// "event: lid-closed" alone cannot say why nothing happened, and host.log is what users send.
	lidMatters := trigger == auto.TriggerLidClosed ||
		(in.LidKnown && !in.LidOpen && (trigger == auto.TriggerPower || trigger == auto.TriggerDisplay))
	if lidMatters && !d.Enter {
		h.Log("not entering Coma (%s): %s", trigger, d.NoEnter)
	}
	if d.Thaw {
		h.thaw(trigger)
	}
	// Entering switches power plans on another goroutine; touching them here could undo that.
	if !h.entering {
		if err := h.Hold.Sync(d.Arm); err != nil {
			h.Log("hold lid action (%v): %v", d.Arm, err)
		}
	}
	if d.Enter && !h.entering {
		h.byHand = false
		h.enter(trigger, false)
	}
	if d.Sleep && !h.entering {
		h.Log("going to sleep (%s, battery %d%%)", trigger, pct)
		h.PowerDown(in.InComa, held.DC)
	}
}

func (h *Host) agentRunning(trigger string) bool {
	now := h.now()
	fresh := trigger == auto.TriggerLidClosed || trigger == auto.TriggerPower || trigger == auto.TriggerResumed
	if !fresh && !h.agentsAt.IsZero() && now.Sub(h.agentsAt) < agentsFresh {
		return h.agents
	}
	running, err := h.Agents()
	if err != nil {
		h.Log("list processes: %v", err)
		return h.agents
	}
	h.agents, h.agentsAt = running, now
	return running
}

func (h *Host) enterByHand(offline bool) {
	if h.entering {
		return // finishEnter answers
	}
	if h.inComa {
		h.EnterResult(nil)
		return
	}
	pct, onAC, ok := h.Battery()
	if ok && !onAC && pct <= h.Settings().BatteryCritical {
		h.EnterResult(errors.New("the battery is too low for Coma, plug in first"))
		return
	}
	h.resting = false
	h.byHand = true
	h.entering = true // the policy must already see Coma, or it forgets that the lid may stay open
	h.step(auto.TriggerHandEnter)
	h.entering = false
	h.enter(auto.TriggerHandEnter, offline)
}

// enter runs aside so that opening the lid can cancel it at any moment.
func (h *Host) enter(trigger string, offline bool) {
	h.Log("entering Coma (%s)", trigger)
	if _, active := h.Session.Current(); active {
		h.heal() // or Enter would take the leftover for a running session
	}
	h.entering = true
	h.offline = offline
	h.aborted.Store(false)
	h.deep.Store(false)
	h.noAgentSince = time.Time{}
	h.KeepAwake(true)
	h.RecoverOnLogin(true)
	cpu := h.Settings().CPUComa
	go func() {
		rep, err := h.Session.Enter(cpu, trigger)
		h.entered <- enterDone{rep, err}
	}()
}

func (h *Host) finishEnter(done enterDone) {
	h.entering = false
	for _, w := range done.rep.Warnings {
		h.Log("warning: %s", w)
	}
	if done.err != nil {
		h.Log("enter failed: %v", done.err)
		h.clearDisplay()
		h.KeepAwake(false)
		h.EnterResult(done.err)
		if errors.Is(done.err, session.ErrIncomplete) {
			h.halfThaw = true
		} else {
			h.RecoverOnLogin(false)
		}
		if errors.Is(done.err, session.ErrAborted) {
			h.step(auto.TriggerTick)
		} else {
			h.step(auto.TriggerEnterFailed)
		}
		return
	}
	h.inComa = true
	h.Log("Coma on: %d frozen, %d slowed", done.rep.Frozen, done.rep.Throttled)
	if h.aborted.Load() {
		h.thaw("thawed while entering")
		h.EnterResult(session.ErrAborted)
		h.step(auto.TriggerTick)
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	h.stopBg = cancel
	go h.Background(ctx, h.offline, h.deep.Load)
	h.EnterResult(nil)
	h.step(auto.TriggerTick) // the lid may have moved meanwhile
	if h.inComa {
		h.followBattery()
	}
}

func (h *Host) thaw(why string) {
	h.aborted.Store(true)
	if h.stopBg != nil {
		h.stopBg()
		h.stopBg = nil
	}
	if !h.inComa && !h.entering {
		return
	}
	h.Log("thawing (%s)", why)
	rep, err := h.Session.Thaw()
	h.inComa = false
	h.clearDisplay()
	h.KeepAwake(false)
	for _, w := range rep.Warnings {
		h.Log("warning: %s", w)
	}
	if err != nil {
		h.Log("thaw: %v", err)
		h.halfThaw = true // retried on every tick, and the login entry stays as a last resort
		return
	}
	h.halfThaw = false
	h.RecoverOnLogin(false)
	h.Log("thawed: %d resumed, %d back to full speed", rep.Frozen, rep.Throttled)
}

// syncDisplay holds the display on only when Windows is about to move a Modern Standby laptop on
// battery into restricted standby. Above the Energy Saver threshold the system request alone keeps
// Coma working with the display off, which is the low-power mode Coma is meant to provide.
func (h *Host) syncDisplay() {
	if h.KeepDisplay == nil {
		return
	}
	want := false
	if h.inComa && !h.entering {
		pct, onAC, ok := h.Battery()
		saver := h.Saver != nil && h.Saver()
		want = ok && !onAC && (saver || (pct >= 0 && pct <= h.Settings().BatteryDeep+displayGuardPct))
	}
	if want == h.displayOn {
		return
	}
	if err := h.KeepDisplay(want); err != nil {
		h.Log("keep display=%v: %v", want, err)
		return
	}
	h.displayOn = want
	if want {
		h.Log("holding display on: Windows saver or low battery")
	} else {
		h.Log("released the display hold")
	}
}

func (h *Host) clearDisplay() {
	if h.displayOn && h.KeepDisplay != nil {
		if err := h.KeepDisplay(false); err != nil {
			h.Log("keep display=false: %v", err)
		}
	}
	h.displayOn = false
}

func (h *Host) followBattery() {
	defer h.syncDisplay()
	s := h.Settings()
	pct, onAC, ok := h.Battery()
	if !ok {
		return
	}
	was := h.deep.Load()
	deep := !onAC && pct <= s.BatteryDeep
	if was && !onAC && pct < s.BatteryDeep+deepRecoverPc {
		deep = true
	}
	if deep == was {
		return
	}
	cpu := s.CPUComa
	if deep {
		cpu = s.CPUDeep
	}
	if err := h.Session.SetDeep(deep, cpu); err != nil {
		h.Log("deep=%v: %v", deep, err)
		return
	}
	h.deep.Store(deep)
	h.Log("deep Coma: %v (battery %d%%)", deep, pct)
}

// restWithoutAgent ends an automatic Coma once there is no agent left to keep awake for.
func (h *Host) restWithoutAgent() {
	open, known := h.LidOpen()
	_, onAC, _ := h.Battery()
	if h.byHand || h.agents || onAC || open || !known {
		h.noAgentSince = time.Time{}
		return
	}
	if h.noAgentSince.IsZero() {
		h.noAgentSince = h.now()
	}
	if h.now().Sub(h.noAgentSince) < noAgentGrace {
		return
	}
	h.Log("no agent is running any more")
	h.thaw("no agent left")
	h.resting = true
	if err := h.Hold.Sync(false); err != nil {
		h.Log("give back lid action: %v", err)
	}
	h.PowerDown(false, auto.LidSleep)
}
