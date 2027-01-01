// Package auto decides when closing the lid should enter Coma, and holds the
// Windows lid action at "do nothing" while it might.
package auto

import "fmt"

// Triggers name the event that caused an evaluation. Anything else, including
// "", is a plain re-check of the current facts.
const (
	TriggerStart       = "start"        // host started; also use for the lid state reported at registration
	TriggerTick        = "tick"         // periodic re-check
	TriggerLidClosed   = "lid-closed"   // a real close, not the initial report
	TriggerLidOpened   = "lid-opened"   // a real open, not the initial report
	TriggerUserBack    = "user-back"    // screen woke while the lid was open
	TriggerPower       = "power"        // charger plugged or unplugged
	TriggerDisplay     = "display"      // external display added or removed
	TriggerAgent       = "agent"        // a coding agent started or exited
	TriggerResumed     = "resumed"      // back from sleep
	TriggerHandEnter   = "hand-enter"   // the user ran `coma enter`
	TriggerHandThaw    = "hand-thaw"    // the user ran `coma thaw`
	TriggerEnterFailed = "enter-failed" // the enter just decided on did not work
)

// RecoverMargin is how far above critical the battery must climb before Coma
// may be entered again, so a gauge hovering at critical does not flap.
const RecoverMargin = 3

// Input is what the host observed. The host fills the first group on every
// evaluation; Policy fills the second.
type Input struct {
	LidOpen, LidKnown bool
	OnAC              bool
	ExternalDisplay   bool
	AgentRunning      bool
	InComa            bool
	Armed             bool // Windows would act on the lid, but Armer is holding it off (Armer.Held)
	Trigger           string
	Battery, Critical int // percent; Battery below 0 means unknown

	HandThawed    bool // thawed by hand, lid not closed again since
	LowSeen       bool // battery reached critical and has not recovered yet
	LidExempt     bool // entered by hand with the lid open, not shut since
	DisplayExempt bool // entered by hand with a display attached, not removed since
}

func (in Input) lidOpen() bool { return in.LidKnown && in.LidOpen }
func (in Input) lidShut() bool { return in.LidKnown && !in.LidOpen }

// critical means running out right now.
func (in Input) critical() bool {
	return !in.OnAC && in.Battery >= 0 && in.Battery <= in.Critical
}

// tooLow also covers an unknown level: Coma keeps the machine awake, so it
// needs to be sure there is charge to spend.
func (in Input) tooLow() bool {
	return in.Battery <= in.Critical || in.Battery < 0 || in.LowSeen
}

// ShouldArm reports whether the lid action on battery must be held at "do
// nothing". It ignores the lid, charger and display on purpose: Windows acts on
// a closed lid the instant one of them changes, before the host could arm.
func ShouldArm(in Input) bool {
	return in.AgentRunning && !in.tooLow()
}

// ShouldEnter reports whether to enter Coma automatically. A manual enter does
// not go through here.
func ShouldEnter(in Input) bool {
	switch in.Trigger {
	case TriggerHandEnter, TriggerHandThaw, TriggerEnterFailed, TriggerLidOpened, TriggerUserBack:
		return false
	}
	return in.lidShut() && !in.OnAC && !in.ExternalDisplay && in.AgentRunning &&
		!in.InComa && !in.HandThawed && !in.tooLow()
}

// WhyNotEnter says in a few words why ShouldEnter is false for in, for the
// log. It is "" exactly when ShouldEnter is true.
func WhyNotEnter(in Input) string {
	switch {
	case ShouldEnter(in):
		return ""
	case !in.LidKnown:
		return "lid state unknown"
	case in.LidOpen:
		return "lid is open"
	case in.Trigger == TriggerHandEnter || in.Trigger == TriggerHandThaw:
		return "started by hand"
	case in.Trigger == TriggerEnterFailed:
		return "the last enter failed"
	case in.Trigger == TriggerLidOpened || in.Trigger == TriggerUserBack:
		return "user is back"
	case in.InComa:
		return "already in Coma"
	case in.OnAC:
		return "plugged in"
	case in.ExternalDisplay:
		return "external display attached"
	case !in.AgentRunning:
		return "no agent seen"
	case in.HandThawed:
		return "thawed by hand, waits for the next close"
	case in.Battery < 0:
		return "battery level unknown"
	case in.Battery <= in.Critical:
		return fmt.Sprintf("battery at %d%%, at or below critical (%d%%)", in.Battery, in.Critical)
	case in.LowSeen:
		return fmt.Sprintf("battery at %d%%, still recovering from critical", in.Battery)
	}
	return "policy said no" // unreachable while this list matches ShouldEnter
}

// ShouldThaw reports whether to leave Coma. Lid and display are judged by their
// state, not only by the event, so a missed event cannot leave Coma stuck on.
func ShouldThaw(in Input) bool {
	if !in.InComa {
		return false
	}
	if in.critical() || in.Trigger == TriggerHandThaw {
		return true
	}
	if in.ExternalDisplay && !in.DisplayExempt {
		return true
	}
	if in.lidOpen() && !in.LidExempt {
		return true
	}
	back := in.Trigger == TriggerLidOpened || in.Trigger == TriggerUserBack
	return back && !in.lidShut()
}

// ShouldSleep reports whether the host must put the machine to sleep itself:
// after a critical thaw, or when the lid is shut and only our hold on the lid
// action stopped Windows from doing it.
func ShouldSleep(in Input) bool {
	if in.InComa {
		return in.critical()
	}
	return in.Armed && in.lidShut() && !in.OnAC && !in.ExternalDisplay &&
		!in.HandThawed && in.Trigger != TriggerHandThaw && in.Trigger != TriggerHandEnter &&
		!ShouldEnter(in)
}

// Decision is what the host should do now, in this order: Thaw, apply Arm with
// Armer.Sync, Enter, Sleep.
type Decision struct {
	Arm, Thaw, Enter, Sleep bool
	NoEnter                 string // WhyNotEnter, when Enter is false
}

// Policy remembers what a single Input cannot show. The zero value is ready.
// Call Step from one goroutine, with freshly read facts, for every event.
type Policy struct {
	handThawed, low          bool
	lidExempt, displayExempt bool
}

func (p *Policy) Step(in Input) Decision {
	if in.Battery >= 0 {
		if in.Battery <= in.Critical {
			p.low = true
		} else if in.Battery >= min(in.Critical+RecoverMargin, 100) {
			p.low = false
		}
	}

	switch {
	case in.Trigger == TriggerHandThaw:
		p.handThawed = !in.lidOpen()
	case in.Trigger == TriggerHandEnter, in.Trigger == TriggerLidClosed, in.lidOpen():
		p.handThawed = false
	}

	if in.Trigger == TriggerHandEnter {
		p.lidExempt, p.displayExempt = true, true
	} else if !in.InComa {
		p.lidExempt, p.displayExempt = false, false
	}
	p.lidExempt = p.lidExempt && !in.lidShut() && in.Trigger != TriggerLidClosed
	p.displayExempt = p.displayExempt && in.ExternalDisplay

	in.HandThawed, in.LowSeen = p.handThawed, p.low
	in.LidExempt, in.DisplayExempt = p.lidExempt, p.displayExempt
	return Decision{Arm: ShouldArm(in), Thaw: ShouldThaw(in), Enter: ShouldEnter(in), Sleep: ShouldSleep(in),
		NoEnter: WhyNotEnter(in)}
}
