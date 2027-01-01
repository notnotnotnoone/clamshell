package auto

import (
	"fmt"
	"testing"
)

var triggers = []string{
	"", TriggerStart, TriggerTick, TriggerLidClosed, TriggerLidOpened, TriggerUserBack, TriggerPower,
	TriggerDisplay, TriggerAgent, TriggerResumed, TriggerHandEnter, TriggerHandThaw, TriggerEnterFailed,
}

const crit = 10

// everyInput visits every combination of booleans, triggers and the battery
// levels around the thresholds.
func everyInput(visit func(Input)) int {
	n := 0
	for bits := 0; bits < 1<<11; bits++ {
		b := func(i int) bool { return bits&(1<<i) != 0 }
		for _, trig := range triggers {
			for _, batt := range []int{-1, 0, crit - 1, crit, crit + 1, crit + RecoverMargin, 100} {
				visit(Input{
					LidOpen: b(0), LidKnown: b(1), OnAC: b(2), ExternalDisplay: b(3), AgentRunning: b(4),
					InComa: b(5), Armed: b(6), HandThawed: b(7), LowSeen: b(8), LidExempt: b(9), DisplayExempt: b(10),
					Trigger: trig, Battery: batt, Critical: crit,
				})
				n++
			}
		}
	}
	return n
}

func TestPropertiesOverEveryInput(t *testing.T) {
	implies := func(a, b bool) bool { return !a || b }
	by := func(in Input, ts ...string) bool {
		for _, x := range ts {
			if in.Trigger == x {
				return true
			}
		}
		return false
	}
	props := []struct {
		words string
		holds func(Input) bool
	}{
		{"a reason is given exactly when not entering", func(in Input) bool {
			why := WhyNotEnter(in)
			return ShouldEnter(in) == (why == "") && why != "policy said no"
		}},
		{"never enter with the lid open", func(in Input) bool { return implies(ShouldEnter(in), !in.LidOpen) }},
		{"never enter when the lid state is unknown", func(in Input) bool { return implies(ShouldEnter(in), in.LidKnown) }},
		{"never enter while plugged in", func(in Input) bool { return implies(ShouldEnter(in), !in.OnAC) }},
		{"never enter with an external display", func(in Input) bool { return implies(ShouldEnter(in), !in.ExternalDisplay) }},
		{"never enter without an agent", func(in Input) bool { return implies(ShouldEnter(in), in.AgentRunning) }},
		{"never enter twice", func(in Input) bool { return implies(ShouldEnter(in), !in.InComa) }},
		{"never enter at or below critical", func(in Input) bool { return implies(ShouldEnter(in), in.Battery > crit) }},
		{"never enter when the battery level is unknown", func(in Input) bool { return implies(ShouldEnter(in), in.Battery >= 0) }},
		{"never enter before the battery recovered from critical", func(in Input) bool { return implies(ShouldEnter(in), !in.LowSeen) }},
		{"never enter again after a hand thaw", func(in Input) bool {
			return implies(ShouldEnter(in), !in.HandThawed && in.Trigger != TriggerHandThaw)
		}},
		{"otherwise a shut lid on battery with an agent always enters", func(in Input) bool {
			ok := in.LidKnown && !in.LidOpen && !in.OnAC && !in.ExternalDisplay && in.AgentRunning && !in.InComa &&
				in.Battery > crit && !in.LowSeen && !in.HandThawed &&
				!by(in, TriggerHandEnter, TriggerHandThaw, TriggerEnterFailed, TriggerLidOpened, TriggerUserBack)
			return implies(ok, ShouldEnter(in))
		}},
		{"whenever entering is possible the lid action is already armed", func(in Input) bool { return implies(ShouldEnter(in), ShouldArm(in)) }},
		{"never arm without an agent", func(in Input) bool { return implies(ShouldArm(in), in.AgentRunning) }},
		{"never arm when low, so Windows handles the lid", func(in Input) bool { return implies(ShouldArm(in), in.Battery > crit && !in.LowSeen) }},
		{"arming does not depend on lid, charger or display", func(in Input) bool {
			o := in
			o.LidOpen, o.LidKnown, o.OnAC, o.ExternalDisplay = !in.LidOpen, !in.LidKnown, !in.OnAC, !in.ExternalDisplay
			return ShouldArm(in) == ShouldArm(o)
		}},
		{"never thaw outside Coma", func(in Input) bool { return implies(ShouldThaw(in), in.InComa) }},
		{"critical on battery always thaws and sleeps", func(in Input) bool {
			return implies(in.InComa && !in.OnAC && in.Battery >= 0 && in.Battery <= crit, ShouldThaw(in) && ShouldSleep(in))
		}},
		{"critical while plugged in is not a reason to thaw", func(in Input) bool {
			o := in
			o.Battery = 100
			return implies(in.OnAC, ShouldThaw(in) == ShouldThaw(o))
		}},
		{"an unknown battery level is not a reason to thaw", func(in Input) bool {
			o := in
			o.Battery = 100
			return implies(in.Battery < 0, ShouldThaw(in) == ShouldThaw(o))
		}},
		{"the lid opening always thaws", func(in Input) bool {
			return implies(in.InComa && in.LidOpen && in.Trigger == TriggerLidOpened, ShouldThaw(in))
		}},
		{"the screen waking always thaws unless the lid is shut", func(in Input) bool {
			return implies(in.InComa && in.Trigger == TriggerUserBack && !(in.LidKnown && !in.LidOpen), ShouldThaw(in))
		}},
		{"an open lid thaws even if the event was missed, unless entered by hand", func(in Input) bool {
			return implies(in.InComa && in.LidKnown && in.LidOpen && !in.LidExempt, ShouldThaw(in))
		}},
		{"a new external display thaws", func(in Input) bool {
			return implies(in.InComa && in.ExternalDisplay && !in.DisplayExempt, ShouldThaw(in))
		}},
		{"a shut lid without display or low battery stays in Coma", func(in Input) bool {
			ok := in.InComa && in.LidKnown && !in.LidOpen && !in.ExternalDisplay && in.Battery > crit && in.Trigger != TriggerHandThaw
			return implies(ok, !ShouldThaw(in) && !ShouldSleep(in))
		}},
		{"never sleep outside Coma unless we are what stopped Windows", func(in Input) bool { return implies(ShouldSleep(in) && !in.InComa, in.Armed) }},
		{"never sleep outside Coma unless the lid is known shut, on battery, undocked", func(in Input) bool {
			return implies(ShouldSleep(in) && !in.InComa, in.LidKnown && !in.LidOpen && !in.OnAC && !in.ExternalDisplay)
		}},
		{"never enter and sleep at once", func(in Input) bool { return !(ShouldEnter(in) && ShouldSleep(in)) }},
		{"a lid closed while armed never leaves the machine awake outside Coma", func(in Input) bool {
			ok := in.Armed && in.Trigger == TriggerLidClosed && in.LidKnown && !in.LidOpen && !in.OnAC && !in.ExternalDisplay && !in.InComa && !in.HandThawed
			return implies(ok, ShouldEnter(in) || ShouldSleep(in))
		}},
		{"a failed enter while armed sleeps instead", func(in Input) bool {
			ok := in.Armed && in.Trigger == TriggerEnterFailed && in.LidKnown && !in.LidOpen && !in.OnAC && !in.ExternalDisplay && !in.InComa && !in.HandThawed
			return implies(ok, ShouldSleep(in))
		}},
		{"entering is never followed by a thaw on the same facts", func(in Input) bool {
			o := in
			o.InComa = true
			return implies(ShouldEnter(in), !ShouldThaw(o))
		}},
		{"thawing is never followed by an enter on the same facts", func(in Input) bool {
			o := in
			o.InComa = false
			return implies(ShouldThaw(in), !ShouldEnter(o))
		}},
	}
	failed := map[string]int{}
	n := everyInput(func(in Input) {
		for _, p := range props {
			if !p.holds(in) {
				if failed[p.words] == 0 {
					t.Errorf("%s: violated by %+v", p.words, in)
				}
				failed[p.words]++
			}
		}
	})
	t.Logf("%d inputs, %d properties", n, len(props))
}

// TestStories plays the rules table, and the awkward cases around it, as event
// sequences. The host's side (applying decisions) is simulated.
func TestStories(t *testing.T) {
	type step struct {
		trig string
		set  func(*Input)
		want string // letters of Thaw, Enter, Sleep in order; "" = nothing
	}
	lid := func(open bool) func(*Input) { return func(in *Input) { in.LidOpen = open } }
	ac := func(on bool) func(*Input) { return func(in *Input) { in.OnAC = on } }
	display := func(on bool) func(*Input) { return func(in *Input) { in.ExternalDisplay = on } }
	agent := func(on bool) func(*Input) { return func(in *Input) { in.AgentRunning = on } }
	batt := func(n int) func(*Input) { return func(in *Input) { in.Battery = n } }
	same := func(*Input) {}
	byHand := func(in *Input) { in.InComa = true }
	thawed := func(in *Input) { in.InComa = false }

	stories := []struct {
		name  string
		start func(*Input)
		steps []step
	}{
		{"close, then open", same, []step{{TriggerLidClosed, lid(false), "E"}, {TriggerTick, same, ""}, {TriggerLidOpened, lid(true), "T"}, {TriggerTick, same, ""}, {TriggerLidClosed, lid(false), "E"}}},
		{"no agent: Windows sleeps by itself", agent(false), []step{{TriggerLidClosed, lid(false), ""}}},
		{"plugged in: left alone, then unplugged in the bag", ac(true), []step{{TriggerLidClosed, lid(false), ""}, {TriggerTick, same, ""}, {TriggerPower, ac(false), "E"}, {TriggerPower, ac(true), ""}}},
		{"docked: left alone, then display unplugged", display(true), []step{{TriggerLidClosed, lid(false), ""}, {TriggerTick, same, ""}, {TriggerDisplay, display(false), "E"}, {TriggerDisplay, display(true), "T"}, {TriggerDisplay, display(false), "E"}}},
		{"unplug the charger while still docked", func(in *Input) { in.OnAC, in.ExternalDisplay = true, true }, []step{{TriggerLidClosed, lid(false), ""}, {TriggerPower, ac(false), ""}, {TriggerDisplay, display(false), "E"}}},
		{"agent starts while the lid is already shut", agent(false), []step{{TriggerLidClosed, lid(false), ""}, {TriggerAgent, agent(true), "E"}}},
		{"agent exits just before the lid closes", same, []step{{TriggerTick, same, ""}, {TriggerLidClosed, func(in *Input) { in.LidOpen, in.AgentRunning = false, false }, "S"}}},
		{"hand thaw holds until the next close", same, []step{
			{TriggerLidClosed, lid(false), "E"}, {TriggerHandThaw, thawed, ""}, {TriggerTick, same, ""}, {TriggerAgent, same, ""},
			{TriggerPower, ac(true), ""}, {TriggerPower, ac(false), ""}, {TriggerDisplay, same, ""}, {TriggerResumed, same, ""},
			{TriggerLidOpened, lid(true), ""}, {TriggerLidClosed, lid(false), "E"}}},
		{"hand thaw asked of the host", same, []step{{TriggerLidClosed, lid(false), "E"}, {TriggerHandThaw, same, "T"}, {TriggerTick, same, ""}, {TriggerLidClosed, same, "E"}}},
		{"hand thaw with the lid open does not block the next close", same, []step{{TriggerHandThaw, same, ""}, {TriggerLidClosed, lid(false), "E"}}},
		{"entered by hand with the lid open", same, []step{{TriggerHandEnter, byHand, ""}, {TriggerTick, same, ""}, {TriggerAgent, agent(false), ""}, {TriggerLidClosed, lid(false), ""}, {TriggerLidOpened, lid(true), "T"}}},
		{"entered by hand, screen wakes", same, []step{{TriggerHandEnter, byHand, ""}, {TriggerUserBack, same, "T"}}},
		{"entered by hand, open event missed after a close", same, []step{{TriggerHandEnter, byHand, ""}, {TriggerLidClosed, lid(false), ""}, {TriggerTick, lid(true), "T"}}},
		{"entered by hand at a docked desk", display(true), []step{{TriggerHandEnter, byHand, ""}, {TriggerTick, same, ""}, {TriggerLidClosed, lid(false), ""}, {TriggerDisplay, display(false), ""}, {TriggerDisplay, display(true), "T"}}},
		{"critical, then a slow recovery", same, []step{
			{TriggerLidClosed, lid(false), "E"}, {TriggerTick, batt(crit + 1), ""}, {TriggerTick, batt(crit), "TS"}, {TriggerResumed, batt(crit + 1), ""},
			{TriggerPower, ac(true), ""}, {TriggerPower, func(in *Input) { in.OnAC, in.Battery = false, crit+RecoverMargin-1 }, ""},
			{TriggerPower, func(in *Input) { in.Battery = crit + RecoverMargin }, "E"}}},
		{"critical while plugged in keeps going", same, []step{{TriggerLidClosed, lid(false), "E"}, {TriggerPower, ac(true), ""}, {TriggerTick, batt(crit - 5), ""}, {TriggerPower, ac(false), "TS"}}},
		{"battery reading lost while in Coma", same, []step{{TriggerLidClosed, lid(false), "E"}, {TriggerTick, batt(-1), ""}, {TriggerTick, batt(50), ""}}},
		{"unknown lid never enters", func(in *Input) { in.LidKnown = false }, []step{{TriggerStart, same, ""}, {TriggerPower, same, ""}, {TriggerAgent, same, ""}}},
		{"host starts with the lid already shut", lid(false), []step{{TriggerStart, same, "E"}}},
	}
	for _, s := range stories {
		t.Run(s.name, func(t *testing.T) {
			var p Policy
			in := Input{LidOpen: true, LidKnown: true, AgentRunning: true, Battery: 80, Critical: crit}
			s.start(&in)
			in.Armed = in.AgentRunning
			for i, st := range s.steps {
				st.set(&in)
				in.Trigger = st.trig
				d := p.Step(in)
				got := ""
				if d.Thaw {
					got += "T"
					in.InComa = false
				}
				if d.Enter {
					got += "E"
					in.InComa = true
				}
				if d.Sleep {
					got += "S"
				}
				in.Armed = d.Arm
				if got != st.want {
					t.Fatalf("step %d (%s): got %q want %q\n%+v", i, st.trig, got, st.want, in)
				}
			}
		})
	}
}

func TestFailedEnterSleepsThenRetries(t *testing.T) {
	var p Policy
	in := Input{LidKnown: true, AgentRunning: true, Armed: true, Battery: 80, Critical: crit, Trigger: TriggerLidClosed}
	if d := p.Step(in); !d.Enter {
		t.Fatal("should enter")
	}
	in.Trigger = TriggerEnterFailed
	if d := p.Step(in); d.Enter || !d.Sleep {
		t.Fatalf("failed enter: %+v", d)
	}
	in.Trigger = TriggerResumed
	if d := p.Step(in); !d.Enter {
		t.Fatalf("after waking: %+v", d)
	}
}

func ExamplePolicy() {
	var p Policy
	d := p.Step(Input{LidKnown: true, LidOpen: false, AgentRunning: true, Battery: 60, Critical: 10, Trigger: TriggerLidClosed})
	fmt.Println(d.Enter, d.Arm)
	// Output: true true
}
