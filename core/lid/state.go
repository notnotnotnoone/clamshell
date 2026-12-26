package lid

// Kind says what happened.
type Kind int

const (
	LidClosed Kind = iota + 1
	LidOpened
	// UserBack: the screen woke from off while the lid was open the whole time,
	// and someone touched the keyboard, mouse or touchpad. Windows also lights
	// the screen by itself, for a notification or a charger.
	UserBack
	// PowerSource: the machine moved between AC, battery and UPS.
	PowerSource
	Suspending
	Resumed
	// SessionEnding: logoff, shutdown, restart, or an installer closing the app.
	// Undo everything, then call Watcher.Ack.
	SessionEnding
)

func (k Kind) String() string {
	switch k {
	case LidClosed:
		return "lid closed"
	case LidOpened:
		return "lid opened"
	case UserBack:
		return "user back"
	case PowerSource:
		return "power source"
	case Suspending:
		return "suspending"
	case Resumed:
		return "resumed"
	case SessionEnding:
		return "session ending"
	}
	return "none"
}

// Event is one change. Initial marks the state Windows reports at registration,
// as opposed to something that just happened.
type Event struct {
	Kind    Kind
	Initial bool
}

// GUID_CONSOLE_DISPLAY_STATE values. 2 is dimmed, which is neither.
const (
	screenOff uint32 = 0
	screenOn  uint32 = 1
)

// state turns raw notifications into events, dropping repeats. Its methods
// return a zero Event when there is nothing to report.
type state struct {
	lidKnown, lidOpen bool
	screenWentOff     bool   // since the last lid transition
	screenOffAt       uint32 // tick count
	awaitInput        bool   // the screen is back on, but maybe nobody is there
	sourceKnown       bool
	source            uint32
	asleep            bool
}

func (s *state) lid(open bool) Event {
	if s.lidKnown && s.lidOpen == open {
		return Event{}
	}
	ev := Event{Kind: LidClosed, Initial: !s.lidKnown}
	if open {
		ev.Kind = LidOpened
	}
	s.lidKnown, s.lidOpen = true, open
	// The screen goes off and on with the lid itself; that is not UserBack.
	s.screenWentOff, s.awaitInput = false, false
	return ev
}

func (s *state) screen(v, now uint32) {
	switch v {
	case screenOff:
		s.screenWentOff, s.screenOffAt, s.awaitInput = true, now, false
	case screenOn:
		if s.screenWentOff && s.lidKnown && s.lidOpen {
			s.awaitInput = true
		}
		s.screenWentOff = false
	}
}

// input takes the tick count of the latest user input. It can lag behind the
// screen: a power button or fingerprint reader wakes it without any.
func (s *state) input(last uint32) Event {
	// The difference stays right when the tick count wraps around.
	if !s.awaitInput || int32(last-s.screenOffAt) <= 0 {
		return Event{}
	}
	s.awaitInput = false
	return Event{Kind: UserBack}
}

func (s *state) powerSource(v uint32) Event {
	if s.sourceKnown && s.source == v {
		return Event{}
	}
	ev := Event{Kind: PowerSource, Initial: !s.sourceKnown}
	s.sourceKnown, s.source = true, v
	return ev
}

// sleep and wake each run several times per cycle: a top-level window gets the
// broadcast as well as the registered notification, and Windows sends a second
// resume message once a user is present.
func (s *state) sleep() Event {
	if s.asleep {
		return Event{}
	}
	s.asleep = true
	return Event{Kind: Suspending}
}

func (s *state) wake() Event {
	if !s.asleep {
		return Event{}
	}
	s.asleep = false
	return Event{Kind: Resumed}
}
