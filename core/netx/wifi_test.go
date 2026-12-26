package netx

import (
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync/atomic"
	"testing"
	"time"
	"unsafe"
)

const iphone = "Daniel’s iPhone"

type fakeWlan struct {
	as        []adapter
	cur       network
	curErr    error
	nets      []network
	afterScan []network
	netsErr   error
	bandOf    map[string]string
	profs     []profile
	scans     int
	joined    string
	closed    atomic.Bool
}

func (f *fakeWlan) adapters() ([]adapter, error)        { return f.as, nil }
func (f *fakeWlan) current(adapter) (network, error)    { return f.cur, f.curErr }
func (f *fakeWlan) bands(adapter) map[string]string     { return f.bandOf }
func (f *fakeWlan) profiles(adapter) ([]profile, error) { return f.profs, nil }
func (f *fakeWlan) connect(_ adapter, n string) error   { f.joined = n; return nil }
func (f *fakeWlan) close()                              { f.closed.Store(true) }
func (f *fakeWlan) networks(adapter) ([]network, error) {
	if f.scans > 0 && f.afterScan != nil {
		return f.afterScan, f.netsErr
	}
	return f.nets, f.netsErr
}
func (f *fakeWlan) scan(adapter) error { f.scans++; return nil }

func use(t *testing.T, f *fakeWlan) {
	t.Helper()
	if f.as == nil {
		f.as = []adapter{{connected: true}}
	}
	oldOpen, oldWait, oldPoll := open, scanWait, scanPoll
	open = func() (wlan, error) { return f, nil }
	scanWait, scanPoll, lastScan = 50*time.Millisecond, time.Millisecond, time.Time{}
	t.Cleanup(func() { open, scanWait, scanPoll, lastScan = oldOpen, oldWait, oldPoll, time.Time{} })
}

func TestStructSizes(t *testing.T) {
	for name, s := range map[string][2]uintptr{
		"WLAN_INTERFACE_INFO":        {unsafe.Sizeof(interfaceInfo{}), 532},
		"WLAN_CONNECTION_ATTRIBUTES": {unsafe.Sizeof(connectionAttributes{}), 604},
		"WLAN_AVAILABLE_NETWORK":     {unsafe.Sizeof(availableNetwork{}), 628},
		"WLAN_BSS_ENTRY":             {unsafe.Sizeof(bssEntry{}), 360},
		"WLAN_PROFILE_INFO":          {unsafe.Sizeof(profileInfo{}), 516},
		"WLAN_CONNECTION_PARAMETERS": {unsafe.Sizeof(connectionParameters{}), 40},
	} {
		if s[0] != s[1] {
			t.Errorf("%s is %d bytes, want %d", name, s[0], s[1])
		}
	}
}

func TestSignalPct(t *testing.T) {
	f := &fakeWlan{cur: network{iphone, 84}}
	use(t, f)
	if ssid, pct, err := SignalPct(); ssid != iphone || pct != 84 || err != nil {
		t.Fatalf("got %q/%d/%v", ssid, pct, err)
	}
	if !f.closed.Load() {
		t.Fatal("session left open")
	}
	use(t, &fakeWlan{as: []adapter{{connected: false}}})
	if ssid, pct, err := SignalPct(); ssid != "" || pct != 0 || err != nil {
		t.Fatalf("disconnected: got %q/%d/%v", ssid, pct, err)
	}
	use(t, &fakeWlan{curErr: ErrLocationDenied})
	if _, _, err := SignalPct(); !errors.Is(err, ErrLocationDenied) {
		t.Fatalf("got %v", err)
	}
	use(t, &fakeWlan{as: []adapter{}})
	if _, _, err := SignalPct(); !errors.Is(err, ErrNoWiFi) {
		t.Fatalf("got %v", err)
	}
}

func TestHungServiceTimesOutAndIsBounded(t *testing.T) {
	use(t, &fakeWlan{})
	oldTimeout, release := callTimeout, make(chan struct{})
	callTimeout = 10 * time.Millisecond
	open = func() (wlan, error) { <-release; return nil, ErrNoWiFi }
	start := time.Now()
	for range 10 {
		if _, _, err := SignalPct(); !errors.Is(err, ErrTimeout) {
			t.Fatalf("got %v", err)
		}
	}
	if len(inFlight) != cap(inFlight) || time.Since(start) > time.Second {
		t.Fatalf("%d stuck calls after %v", len(inFlight), time.Since(start))
	}
	close(release)
	for end := time.Now().Add(time.Second); len(inFlight) > 0; time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("slots not released")
		}
	}
	callTimeout = oldTimeout
}

func TestScanVisibleDetailed(t *testing.T) {
	use(t, &fakeWlan{
		nets:   []network{{"Weak", 40}, {"", 99}, {iphone, 72}, {iphone, 90}},
		bandOf: map[string]string{iphone: "5 GHz"},
	})
	got, err := ScanVisibleDetailed()
	want := []VisibleNetwork{{iphone, 90, -55, "5 GHz"}, {"Weak", 40, -80, ""}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, %v", got, err)
	}
	if names, _ := ScanVisible(); !reflect.DeepEqual(names, []string{iphone, "Weak"}) {
		t.Fatalf("got %v", names)
	}
}

func TestVisibleScansBeforeSayingMissing(t *testing.T) {
	f := &fakeWlan{nets: []network{{"Home", 80}}, afterScan: []network{{"Home", 80}, {iphone, 60}}}
	use(t, f)
	if ok, err := Visible("daniel's iphone"); !ok || err != nil {
		t.Fatalf("got %v, %v", ok, err)
	}
	f = &fakeWlan{nets: []network{{"Home", 80}}}
	use(t, f)
	for range 3 {
		if ok, err := Visible(iphone); ok || err != nil {
			t.Fatalf("got %v, %v", ok, err)
		}
	}
	if f.scans != 1 {
		t.Fatalf("%d scans, want 1 (rate limit)", f.scans)
	}
	use(t, &fakeWlan{netsErr: ErrLocationDenied})
	if ok, err := Visible(iphone); ok || !errors.Is(err, ErrLocationDenied) {
		t.Fatalf("denied must not read as missing: %v, %v", ok, err)
	}
}

func TestListAllWiFi(t *testing.T) {
	use(t, &fakeWlan{
		cur:   network{"Home", 80},
		nets:  []network{{"Cafe", 50}, {"Home", 80}},
		profs: []profile{{"home 2", "Home"}, {"iPhone profile", iphone}, {"Unreadable", ""}},
	})
	if got := ListAllWiFi(); !reflect.DeepEqual(got, []string{"Home", "Cafe", iphone, "Unreadable"}) {
		t.Fatalf("got %q", got)
	}
}

func TestConnectFindsProfileBySSID(t *testing.T) {
	f := &fakeWlan{profs: []profile{{"Daniel's iPhone", "Other"}, {"Phone 2", iphone}}}
	use(t, f)
	if err := Connect("Daniel's iPhone"); err != nil || f.joined != "Phone 2" {
		t.Fatalf("joined %q, %v", f.joined, err)
	}
	f = &fakeWlan{profs: []profile{{iphone, ""}}}
	use(t, f)
	if err := Connect("Daniel's iPhone"); err != nil || f.joined != iphone {
		t.Fatalf("joined %q, %v", f.joined, err)
	}
	f = &fakeWlan{profs: []profile{{"Home", "Home"}}}
	use(t, f)
	if err := Connect(iphone); err == nil || f.joined != "" {
		t.Fatalf("joined %q, %v", f.joined, err)
	}
}

func TestSSIDFromProfile(t *testing.T) {
	const head = `<?xml version="1.0" encoding="UTF-16"?><WLANProfile xmlns="http://www.microsoft.com/networking/WLAN/profile/v1"><name>x</name><SSIDConfig><SSID>`
	const tail = `</SSID></SSIDConfig></WLANProfile>`
	for in, want := range map[string]string{
		head + `<hex>44616E69656CE2809973206950686F6E65</hex><name>Daniel?s iPhone</name>` + tail: iphone,
		head + `<name>A &amp; B</name>` + tail:                                                    "A & B",
		"junk":                                                                                    "",
	} {
		if got := ssidFromProfile(in); got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
}

func TestSameSSID(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{
		{iphone, "Daniel's iPhone", true},
		{" daniel\u2018s IPHONE ", iphone, true},
		{"Home", "Home2", false},
		{"", "", false},
		{"  ", "", false},
	} {
		if got := SameSSID(c.a, c.b); got != c.want {
			t.Errorf("SameSSID(%q, %q) = %v", c.a, c.b, got)
		}
	}
	if !ContainsSSID([]string{"Home", iphone}, "daniel's iphone") || ContainsSSID([]string{"Home", ""}, " ") {
		t.Error("ContainsSSID mismatch")
	}
}

func TestPctToDbm(t *testing.T) {
	for pct, want := range map[int]int{100: -50, 80: -60, 60: -70, 0: -100, -5: -100} {
		if got := PctToDbm(pct); got != want {
			t.Errorf("PctToDbm(%d) = %d, want %d", pct, got, want)
		}
	}
}

func TestBandName(t *testing.T) {
	for khz, want := range map[uint32]string{0: "", 2_437_000: "2.4 GHz", 5_180_000: "5 GHz", 5_955_000: "6 GHz"} {
		if got := bandName(khz); got != want {
			t.Errorf("bandName(%d) = %q, want %q", khz, got, want)
		}
	}
}

func closedPort(t *testing.T) string {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().String()
}

func TestPingSurvivesOneBlockedTarget(t *testing.T) {
	old := probeTargets
	defer func() { probeTargets = old }()
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()

	probeTargets = []string{closedPort(t), srv.Listener.Addr().String()}
	if ms, ok := PingMS(3 * time.Second); !ok || ms < 1 {
		t.Fatalf("got %d, %v", ms, ok)
	}
	probeTargets = []string{closedPort(t)}
	if Alive(200 * time.Millisecond) {
		t.Fatal("alive with nothing listening")
	}
}

func TestHoldPingFallsBackAndDoesNotFollowRedirects(t *testing.T) {
	old := holdURLs
	defer func() { holdURLs = old }()
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		http.Redirect(w, r, "/login", http.StatusFound)
	}))
	defer srv.Close()
	holdURLs = []string{"http://" + closedPort(t), srv.URL}
	if !HoldPing(6*time.Second) || hits.Load() != 1 {
		t.Fatalf("hits=%d", hits.Load())
	}
}
