package power

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

const (
	userGUID  = "11111111-1111-1111-1111-111111111111"
	comaGUID  = "c0c0c0c0-0000-0000-0000-000000000001"
	comaGUID2 = "c0c0c0c0-0000-0000-0000-000000000002"
	comaGUID3 = "c0c0c0c0-0000-0000-0000-000000000003"
)

type key struct {
	scheme string
	s      setting
	src    source
}

type fake struct {
	plans      []Plan // Active unused; see current
	current    string
	values     map[key]uint32
	missing    map[setting]bool
	removeErrs int // fail this many removes
	nameErr    error
	dupErr     error // reported although the copy was made
	noWrite    map[key]bool
	onSleep    func(n int) // runs during the nth sleep, to race with the code under test
	sleeps     int
	mutations  []string
}

func newFake(current string, plans ...Plan) *fake {
	return &fake{plans: plans, current: current, values: map[key]uint32{}, missing: map[setting]bool{}}
}

func (f *fake) manager() manager {
	return manager{sys: f, sleep: func(time.Duration) {
		f.sleeps++
		if f.onSleep != nil {
			f.onSleep(f.sleeps)
		}
	}}
}

func (f *fake) index(g string) int {
	return slices.IndexFunc(f.plans, func(p Plan) bool { return p.GUID == g })
}

func (f *fake) log(format string, a ...any) {
	f.mutations = append(f.mutations, fmt.Sprintf(format, a...))
}

func (f *fake) schemes() (out []string, _ error) {
	for _, p := range f.plans {
		out = append(out, p.GUID)
	}
	return out, nil
}

func (f *fake) active() (string, error) { return f.current, nil }

func (f *fake) setActive(g string) error {
	f.log("activate %s", g)
	if f.index(g) < 0 {
		return windows.ERROR_FILE_NOT_FOUND
	}
	f.current = g
	return nil
}

func (f *fake) duplicate(g, as string) (string, error) {
	i := f.index(g)
	if i < 0 {
		return "", windows.ERROR_FILE_NOT_FOUND
	}
	f.log("duplicate %s", g)
	f.plans = append(f.plans, Plan{GUID: as, Name: f.plans[i].Name})
	if f.dupErr != nil {
		return "", f.dupErr
	}
	return as, nil
}

func (f *fake) remove(g string) error {
	f.log("remove %s", g)
	if f.removeErrs > 0 {
		f.removeErrs--
		return windows.ERROR_ACCESS_DENIED
	}
	f.plans = slices.Delete(f.plans, f.index(g), f.index(g)+1)
	return nil
}

func (f *fake) name(g string) (string, error) {
	if i := f.index(g); i >= 0 {
		return f.plans[i].Name, nil
	}
	return "", windows.ERROR_FILE_NOT_FOUND
}

func (f *fake) setName(g, name string) error {
	if f.nameErr != nil {
		return f.nameErr
	}
	f.plans[f.index(g)].Name = name
	return nil
}

func (f *fake) read(g string, s setting, src source) (uint32, error) {
	if f.missing[s] {
		return 0, windows.ERROR_FILE_NOT_FOUND
	}
	return f.values[key{g, s, src}], nil
}

func (f *fake) write(g string, s setting, src source, v uint32) error {
	f.log("write %s", g)
	if f.missing[s] || f.noWrite[key{g, s, src}] {
		return windows.ERROR_FILE_NOT_FOUND
	}
	f.values[key{g, s, src}] = v
	return nil
}

var (
	balanced = Plan{GUID: balancedGUID, Name: "Balanced"}
	user     = Plan{GUID: userGUID, Name: "My plan"}
	coma     = Plan{GUID: comaGUID, Name: ComaName}
	coma2    = Plan{GUID: comaGUID2, Name: ComaName}
)

func TestIsComa(t *testing.T) {
	for _, c := range []struct {
		p    Plan
		want bool
	}{
		{coma, true},
		{Plan{GUID: userGUID, Name: "coma"}, false},
		{Plan{GUID: userGUID, Name: "My Coma plan"}, false},
		{Plan{GUID: userGUID, Name: "Coma 2"}, false},
		{Plan{GUID: userGUID}, false},
		{Plan{GUID: comaPrefix + "0123-456789abcdef", Name: "Balanced"}, true},
		{Plan{GUID: strings.ToUpper(balancedGUID), Name: ComaName}, false},
	} {
		if got := IsComa(c.p); got != c.want {
			t.Errorf("IsComa(%+v) = %v", c.p, got)
		}
	}
}

func TestPickOriginal(t *testing.T) {
	for name, c := range map[string]struct {
		plans     []Plan
		preferred string
		want      string
	}{
		"preferred":            {[]Plan{coma, balanced, user}, userGUID, userGUID},
		"preferred formatting": {[]Plan{balanced, user}, "{" + strings.ToUpper(userGUID) + "}", userGUID},
		"preferred is coma":    {[]Plan{coma, user, balanced}, comaGUID, balancedGUID},
		"preferred is gone":    {[]Plan{user, balanced}, comaGUID2, balancedGUID},
		"no balanced":          {[]Plan{coma, user}, "", userGUID},
		"only coma":            {[]Plan{coma, coma2}, comaGUID, ""},
		"none":                 {nil, "", ""},
	} {
		if got := PickOriginal(c.plans, c.preferred); got != c.want {
			t.Errorf("%s: got %q, want %q", name, got, c.want)
		}
	}
}

func TestHeal(t *testing.T) {
	lookalike := Plan{GUID: userGUID, Name: "My coma plan"}
	for name, c := range map[string]struct {
		current    string
		plans      []Plan
		preferred  string
		removeErrs int
		wantActive string
		wantPlans  []Plan
	}{
		"coma active":        {comaGUID, []Plan{balanced, user, coma}, userGUID, 0, userGUID, []Plan{balanced, user}},
		"preferred is coma":  {comaGUID, []Plan{balanced, user, coma}, comaGUID, 0, balancedGUID, []Plan{balanced, user}},
		"preferred is gone":  {comaGUID, []Plan{coma, user}, comaGUID3, 0, userGUID, []Plan{user}},
		"several leftovers":  {comaGUID2, []Plan{coma, balanced, coma2}, "", 0, balancedGUID, []Plan{balanced}},
		"inactive leftover":  {userGUID, []Plan{coma, balanced, user}, balancedGUID, 0, userGUID, []Plan{balanced, user}},
		"delete fails once":  {balancedGUID, []Plan{balanced, coma}, "", 1, balancedGUID, []Plan{balanced}},
		"lookalike survives": {comaGUID, []Plan{lookalike, coma}, "", 0, userGUID, []Plan{lookalike}},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFake(c.current, c.plans...)
			f.removeErrs = c.removeErrs
			changed, err := f.manager().heal(c.preferred)
			if err != nil || !changed {
				t.Fatalf("changed=%v err=%v", changed, err)
			}
			if f.current != c.wantActive || !slices.Equal(f.plans, c.wantPlans) {
				t.Fatalf("active=%s plans=%v", f.current, f.plans)
			}
		})
	}
}

func TestHealDoesNothingWhenHealthy(t *testing.T) {
	f := newFake(userGUID, balanced, user, Plan{GUID: comaGUID, Name: "Coma-ish"})
	changed, err := f.manager().heal(balancedGUID)
	if changed || err != nil || len(f.mutations) != 0 || f.sleeps != 0 {
		t.Fatalf("changed=%v err=%v mutations=%v", changed, err, f.mutations)
	}
}

// Another process keeps putting Coma back for longer than a single Activate is willing to fight.
func TestHealSurvivesRacingReactivation(t *testing.T) {
	f := newFake(comaGUID, balanced, coma)
	f.onSleep = func(n int) {
		if n <= activateTries+1 {
			f.current = comaGUID
		}
	}
	changed, err := f.manager().heal("")
	if err != nil || !changed || f.current != balancedGUID || f.index(comaGUID) >= 0 {
		t.Fatalf("changed=%v err=%v active=%s plans=%v", changed, err, f.current, f.plans)
	}
}

func TestHealOnlyComaPlans(t *testing.T) {
	f := newFake(comaGUID, coma, coma2)
	changed, err := f.manager().heal(comaGUID)
	if err == nil {
		t.Fatal("want an error when no plan can replace Coma")
	}
	if !changed || f.current != comaGUID || !slices.Equal(f.plans, []Plan{coma}) {
		t.Fatalf("changed=%v active=%s plans=%v", changed, f.current, f.plans)
	}
	if !slices.Contains(f.mutations, "activate "+balancedGUID) {
		t.Fatal("Balanced was never tried")
	}
}

func TestActivate(t *testing.T) {
	f := newFake(comaGUID, balanced, coma)
	f.onSleep = func(n int) {
		if n == 1 {
			f.current = comaGUID
		}
	}
	if err := f.manager().activate(strings.ToUpper(balancedGUID)); err != nil || f.current != balancedGUID {
		t.Fatalf("one race: err=%v active=%s", err, f.current)
	}

	f.onSleep = func(int) { f.current = comaGUID }
	if err := f.manager().activate(balancedGUID); err == nil {
		t.Fatal("a switch that never sticks must be an error")
	}
	if err := newFake(balancedGUID, balanced).manager().activate(userGUID); !errors.Is(err, windows.ERROR_FILE_NOT_FOUND) {
		t.Fatalf("missing plan: %v", err)
	}
	if err := f.manager().activate(""); err == nil {
		t.Fatal("empty GUID accepted")
	}
}

func TestDeleteRefusals(t *testing.T) {
	f := newFake(comaGUID, balanced, user, coma)
	for _, g := range []string{comaGUID, userGUID, balancedGUID, "", "scheme_current"} {
		if err := f.manager().delete(g); err == nil {
			t.Errorf("Delete(%q) was allowed", g)
		}
	}
	if err := f.manager().delete(comaGUID2); err != nil {
		t.Errorf("already gone: %v", err)
	}
	if len(f.mutations) != 0 {
		t.Fatalf("mutations: %v", f.mutations)
	}
}

func TestDeleteKeepsFailing(t *testing.T) {
	f := newFake(balancedGUID, balanced, coma)
	f.removeErrs = 99
	if err := f.manager().delete(comaGUID); !errors.Is(err, windows.ERROR_ACCESS_DENIED) {
		t.Fatalf("err = %v", err)
	}
}

func TestClone(t *testing.T) {
	f := newFake(balancedGUID, balanced)
	g, err := f.manager().clone(balancedGUID, ComaName)
	if err != nil || !slices.Contains(f.plans, Plan{GUID: g, Name: ComaName}) {
		t.Fatalf("g=%s err=%v plans=%v", g, err, f.plans)
	}

	f = newFake(balancedGUID, balanced)
	f.nameErr = windows.ERROR_ACCESS_DENIED
	if _, err := f.manager().clone(balancedGUID, ComaName); err == nil || len(f.plans) != 1 {
		t.Fatalf("failed rename left a nameless copy: err=%v plans=%v", err, f.plans)
	}
}

// Whatever goes wrong while cloning, Heal must be able to finish the job.
func TestFailedCloneIsNeverLost(t *testing.T) {
	for name, broken := range map[string]fake{
		"naming fails":                 {nameErr: windows.ERROR_ACCESS_DENIED},
		"naming and removal fail":      {nameErr: windows.ERROR_ACCESS_DENIED, removeErrs: 1},
		"copy reports an error":        {dupErr: windows.ERROR_ACCESS_DENIED},
		"copy errors, removal as well": {dupErr: windows.ERROR_ACCESS_DENIED, removeErrs: 1},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFake(userGUID, balanced, user)
			f.nameErr, f.dupErr, f.removeErrs = broken.nameErr, broken.dupErr, broken.removeErrs
			if g, err := f.manager().clone(userGUID, ComaName); !errors.Is(err, windows.ERROR_ACCESS_DENIED) || g != "" {
				t.Fatalf("g=%q err=%v", g, err)
			}
			if left := len(f.plans) - 2; left != broken.removeErrs {
				t.Fatalf("%d copies left", left)
			}
			if _, err := f.manager().heal(""); err != nil || !slices.Equal(f.plans, []Plan{balanced, user}) {
				t.Fatalf("err=%v plans=%v", err, f.plans)
			}
		})
	}
}

func TestTuneComaCannotStayAwake(t *testing.T) {
	for _, c := range []struct {
		name  string
		k     key
		fatal bool
	}{
		{"standby on battery", key{comaGUID, standbyIdle, onDC}, true},
		{"lid on battery", key{comaGUID, lidAction, onDC}, true},
		{"lid plugged in", key{comaGUID, lidAction, onAC}, false},
		{"screen", key{comaGUID, videoIdle, onDC}, false},
		{"cpu", key{comaGUID, cpuClasses[0].max, onDC}, false},
		{"cpu plugged in", key{comaGUID, cpuClasses[0].max, onAC}, false},
	} {
		f := newFake(balancedGUID, balanced, coma)
		f.noWrite = map[key]bool{c.k: true}
		err := f.manager().tuneComa(comaGUID, 25)
		if errors.Is(err, ErrCannotStayAwake) != c.fatal || !errors.Is(err, windows.ERROR_FILE_NOT_FOUND) {
			t.Errorf("%s: %v", c.name, err)
		}
	}
	// Refused before anything was written, so the plan would not hold either.
	if err := newFake(balancedGUID, balanced).manager().tuneComa(comaGUID, 25); !errors.Is(err, ErrCannotStayAwake) {
		t.Errorf("missing plan: %v", err)
	}
}

func TestTuneComa(t *testing.T) {
	f := newFake(balancedGUID, balanced, coma)
	f.values[key{comaGUID, cpuClasses[0].min, onDC}] = 50
	f.values[key{comaGUID, cpuClasses[0].min, onAC}] = 50
	f.values[key{comaGUID, cpuClasses[1].min, onDC}] = 5
	f.values[key{comaGUID, standbyIdle, onDC}] = 900
	f.values[key{comaGUID, standbyIdle, onAC}] = 900
	f.values[key{comaGUID, lidAction, onAC}] = 1
	f.values[key{comaGUID, lidAction, onDC}] = 1
	f.values[key{comaGUID, boostMode, onAC}] = 2
	f.values[key{comaGUID, boostMode, onDC}] = 2
	f.values[key{comaGUID, unattendedIdle, onDC}] = 120
	if err := f.manager().tuneComa(comaGUID, 25); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name string
		s    setting
		src  source
		want uint32
	}{
		{"standby dc", standbyIdle, onDC, 0},
		{"standby ac untouched", standbyIdle, onAC, 900},
		{"unattended dc", unattendedIdle, onDC, 0},
		{"monitor dc", videoIdle, onDC, 60},
		{"lid ac", lidAction, onAC, 0},
		{"lid dc", lidAction, onDC, 0},
		{"boost ac", boostMode, onAC, 0},
		{"boost dc", boostMode, onDC, 0},
		{"max class 0 ac", cpuClasses[0].max, onAC, 25},
		{"max class 0 dc", cpuClasses[0].max, onDC, 25},
		{"max class 1 ac", cpuClasses[1].max, onAC, 25},
		{"max class 1 dc", cpuClasses[1].max, onDC, 25},
		{"max class 2 ac", cpuClasses[2].max, onAC, 25},
		{"max class 2 dc", cpuClasses[2].max, onDC, 25},
		{"min lowered to max ac", cpuClasses[0].min, onAC, 25},
		{"min lowered to max dc", cpuClasses[0].min, onDC, 25},
		{"min already low", cpuClasses[1].min, onDC, 5},
	} {
		if got := f.values[key{comaGUID, c.s, c.src}]; got != c.want {
			t.Errorf("%s = %d, want %d", c.name, got, c.want)
		}
	}
	if f.current != balancedGUID || slices.ContainsFunc(f.mutations, func(m string) bool { return m != "write "+comaGUID }) {
		t.Errorf("touched something else: active=%s %v", f.current, f.mutations)
	}
}

func TestTuneComaMissingSettings(t *testing.T) {
	f := newFake(balancedGUID, balanced, coma)
	for _, s := range []setting{boostMode, unattendedIdle, cpuClasses[1].min, cpuClasses[1].max, cpuClasses[2].min, cpuClasses[2].max} {
		f.missing[s] = true
	}
	if err := f.manager().tuneComa(comaGUID, 25); err != nil {
		t.Fatalf("optional settings must not fail: %v", err)
	}

	f.missing[lidAction] = true
	if err := f.manager().tuneComa(comaGUID, 40); err == nil {
		t.Fatal("a missing lid action must be reported")
	}
	if got := f.values[key{comaGUID, cpuClasses[0].max, onDC}]; got != 40 {
		t.Fatalf("one failure skipped the CPU cap: %d", got)
	}
}

func TestCapsNeverTouchUserPlans(t *testing.T) {
	f := newFake(userGUID, user, balanced, coma)
	m := f.manager()
	if m.tuneComa(userGUID, 25) == nil || m.setCPUMax(balancedGUID, 25) == nil || len(f.mutations) != 0 {
		t.Fatalf("mutations: %v", f.mutations)
	}
}

func TestSetCPUMax(t *testing.T) {
	for in, want := range map[int]uint32{-1: 5, 0: 5, 15: 15, 100: 100, 900: 100} {
		f := newFake(balancedGUID, balanced, coma)
		if err := f.manager().setCPUMax(comaGUID, in); err != nil {
			t.Fatal(err)
		}
		if got := f.values[key{comaGUID, cpuClasses[0].max, onAC}]; got != want {
			t.Errorf("SetCPUMax(%d) wrote %d plugged in", in, got)
		}
		if got := f.values[key{comaGUID, cpuClasses[0].max, onDC}]; got != want {
			t.Errorf("SetCPUMax(%d) wrote %d on battery", in, got)
		}
		if slices.Contains(f.mutations, "activate "+comaGUID) {
			t.Error("an inactive plan was activated")
		}
	}

	f := newFake(comaGUID, balanced, coma)
	if err := f.manager().setCPUMax(comaGUID, 15); err != nil || !slices.Contains(f.mutations, "activate "+comaGUID) {
		t.Fatalf("active plan not re-applied: err=%v %v", err, f.mutations)
	}
}

func TestSetLidAction(t *testing.T) {
	f := newFake(userGUID, balanced, user)
	m := f.manager()
	if err := m.setLidAction(balancedGUID, 1, 2); err != nil {
		t.Fatal(err)
	}
	if ac, dc, err := m.lidAction(balancedGUID); ac != 1 || dc != 2 || err != nil {
		t.Fatalf("ac=%d dc=%d err=%v", ac, dc, err)
	}
	if f.current != userGUID || slices.Contains(f.mutations, "activate "+balancedGUID) {
		t.Fatal("an inactive plan was activated")
	}
	if err := m.setLidAction(userGUID, 0, 0); err != nil || !slices.Contains(f.mutations, "activate "+userGUID) {
		t.Fatalf("active plan not re-applied: %v", err)
	}
}

// Read-only check of the real bindings and setting GUIDs.
func TestLiveReadOnly(t *testing.T) {
	plans, err := List()
	if err != nil {
		t.Fatal(err)
	}
	active, err := ActiveGUID()
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, p := range plans {
		t.Logf("%s %q active=%v coma=%v", p.GUID, p.Name, p.Active, IsComa(p))
		found = found || p.Active && p.GUID == active
	}
	if !found {
		t.Fatalf("active plan %s is not in the list", active)
	}
	ac, dc, err := LidAction(active)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("lid ac=%d dc=%d", ac, dc)
	for name, s := range map[string]setting{
		"standby": standbyIdle, "monitor": videoIdle, "cpu max": cpuClasses[0].max, "cpu min": cpuClasses[0].min,
	} {
		v, err := live.sys.read(active, s, onDC)
		if err != nil {
			t.Errorf("%s: %v", name, err)
		}
		t.Logf("%s dc=%d", name, v)
	}
	for name, s := range map[string]setting{"cpu max1": cpuClasses[1].max, "cpu max2": cpuClasses[2].max, "boost": boostMode, "unattended": unattendedIdle} {
		v, err := live.sys.read(active, s, onDC)
		t.Logf("%s dc=%d err=%v", name, v, err)
	}
}
