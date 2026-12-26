// Package netx reads and joins Wi-Fi through wlanapi.dll and probes the internet connection.
//
// It does not shell out to netsh: that is localized, mangles non-ASCII names, can hang, and asks the same
// WLAN service (behind the same Location gate), so it would not help as a fallback either.
package netx

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
)

// VisibleNetwork holds a scanned Wi-Fi network's SSID and signal strength.
type VisibleNetwork struct {
	SSID      string
	SignalPct int
	Dbm       int
	Band      string
}

// ErrTimeout means the WLAN service did not answer in time.
var ErrTimeout = errors.New("the Windows WLAN service is not responding")

var (
	open          = openWlan
	callTimeout   = 3 * time.Second
	scanWait      = 4 * time.Second // drivers finish a scan within 4 s
	scanPoll      = 400 * time.Millisecond
	scanEvery     = 30 * time.Second // scanning interrupts traffic, so not on every look
	scanMu        sync.Mutex
	lastScan      time.Time
	inFlight      = make(chan struct{}, 4) // bounds goroutines stuck on a hung service
	nameNormalize = strings.NewReplacer("\u2019", "'", "\u2018", "'", "\u02BC", "'", "\u00A0", " ")
)

// withWlan runs fn on its own goroutine because WLAN calls are RPCs that cannot be cancelled.
func withWlan[T any](timeout time.Duration, fn func(wlan, []adapter) (T, error)) (T, error) {
	type result struct {
		v   T
		err error
	}
	var zero T
	select {
	case inFlight <- struct{}{}:
	default:
		return zero, ErrTimeout
	}
	done := make(chan result, 1)
	go func() {
		defer func() { <-inFlight }()
		var res result
		defer func() { done <- res }()
		w, err := open()
		if err != nil {
			res.err = err
			return
		}
		defer w.close()
		as, err := w.adapters()
		if err == nil && len(as) == 0 {
			err = ErrNoWiFi
		}
		if err != nil {
			res.err = err
			return
		}
		res.v, res.err = fn(w, as)
	}()
	t := time.NewTimer(timeout)
	defer t.Stop()
	select {
	case r := <-done:
		return r.v, r.err
	case <-t.C:
		return zero, ErrTimeout
	}
}

// SignalPct returns the connected SSID and its signal quality. It is "", 0, nil when Wi-Fi is on but not
// connected, and an error (ErrNoWiFi, ErrLocationDenied, ErrTimeout) when that cannot be known.
func SignalPct() (ssid string, pct int, err error) {
	n, err := withWlan(callTimeout, current)
	return n.ssid, n.pct, err
}

func current(w wlan, as []adapter) (network, error) {
	var firstErr error
	for _, a := range as {
		if !a.connected {
			continue
		}
		n, err := w.current(a)
		if err == nil && n.ssid != "" {
			return n, nil
		}
		if firstErr == nil {
			firstErr = err
		}
	}
	return network{}, firstErr
}

// ScanVisible returns the SSIDs Windows currently knows about, strongest first. It answers from the cached
// list and refreshes that in the background; use Visible to decide that a network is missing.
func ScanVisible() ([]string, error) {
	nets, err := ScanVisibleDetailed()
	names := make([]string, 0, len(nets))
	for _, n := range nets {
		names = append(names, n.SSID)
	}
	return names, err
}

// ScanVisibleDetailed is ScanVisible with signal and band.
func ScanVisibleDetailed() ([]VisibleNetwork, error) {
	return withWlan(callTimeout, func(w wlan, as []adapter) ([]VisibleNetwork, error) {
		requestScan(w, as)
		return visible(w, as)
	})
}

// Visible reports whether ssid is in range. A phone hotspot is often absent from the cached list, so before
// saying no it asks for a fresh scan (at most every 30 s) and waits up to 4 s. On an error, notably
// ErrLocationDenied, the answer is unknown rather than no.
func Visible(ssid string) (bool, error) {
	if nameKey(ssid) == "" {
		return false, nil
	}
	return withWlan(scanWait+callTimeout/3, func(w wlan, as []adapter) (bool, error) {
		found, err := inRange(w, as, ssid)
		if found || err != nil || !requestScan(w, as) {
			return found, err
		}
		for end := time.Now().Add(scanWait); time.Now().Before(end); {
			time.Sleep(scanPoll)
			if found, err = inRange(w, as, ssid); found || err != nil {
				break
			}
		}
		return found, err
	})
}

// requestScan starts a scan unless one was started recently, and reports whether it did.
func requestScan(w wlan, as []adapter) bool {
	scanMu.Lock()
	defer scanMu.Unlock()
	if !lastScan.IsZero() && time.Since(lastScan) < scanEvery {
		return false
	}
	lastScan = time.Now()
	started := false
	for _, a := range as {
		if w.scan(a) == nil {
			started = true
		}
	}
	return started
}

func inRange(w wlan, as []adapter, ssid string) (bool, error) {
	nets, err := visible(w, as)
	for _, n := range nets {
		if SameSSID(n.SSID, ssid) {
			return true, nil
		}
	}
	return false, err
}

// visible merges all adapters, keeping the strongest entry per SSID. It fails only if every adapter does.
func visible(w wlan, as []adapter) ([]VisibleNetwork, error) {
	best := map[string]VisibleNetwork{}
	var firstErr error
	worked := false
	for _, a := range as {
		nets, err := w.networks(a)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		worked = true
		bands := w.bands(a)
		for _, n := range nets {
			if n.ssid == "" {
				continue
			}
			if old, seen := best[n.ssid]; !seen || n.pct > old.SignalPct {
				best[n.ssid] = VisibleNetwork{SSID: n.ssid, SignalPct: n.pct, Dbm: PctToDbm(n.pct), Band: bands[n.ssid]}
			}
		}
	}
	if !worked {
		return nil, firstErr
	}
	out := make([]VisibleNetwork, 0, len(best))
	for _, n := range best {
		out = append(out, n)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].SignalPct != out[j].SignalPct {
			return out[i].SignalPct > out[j].SignalPct
		}
		return out[i].SSID < out[j].SSID
	})
	return out, nil
}

// ListAllWiFi merges the connected SSID, visible networks and saved profiles into one deduplicated list.
func ListAllWiFi() []string {
	out, _ := withWlan(callTimeout, func(w wlan, as []adapter) ([]string, error) {
		var out []string
		seen := map[string]bool{}
		add := func(name string) {
			if k := nameKey(name); k != "" && !seen[k] {
				seen[k] = true
				out = append(out, strings.TrimSpace(name))
			}
		}
		if n, err := current(w, as); err == nil {
			add(n.ssid)
		}
		requestScan(w, as)
		nets, _ := visible(w, as)
		for _, n := range nets {
			add(n.SSID)
		}
		for _, a := range as {
			ps, _ := w.profiles(a)
			for _, p := range ps {
				if p.ssid != "" {
					add(p.ssid)
				} else {
					add(p.name)
				}
			}
		}
		return out, nil
	})
	return out
}

// Connect asks Windows to join ssid with its saved profile, whatever that profile is called. It returns once
// Windows accepts the request; the join itself finishes later.
func Connect(ssid string) error {
	if nameKey(ssid) == "" {
		return errors.New("no Wi-Fi name given")
	}
	_, err := withWlan(callTimeout, func(w wlan, as []adapter) (struct{}, error) {
		var listErr error
		for _, a := range as {
			ps, err := w.profiles(a)
			if err != nil {
				listErr = err
				continue
			}
			if name, ok := pickProfile(ps, ssid); ok {
				return struct{}{}, w.connect(a, name)
			}
		}
		if listErr != nil {
			return struct{}{}, listErr
		}
		return struct{}{}, fmt.Errorf("no saved Wi-Fi profile for %q: join it once by hand first", ssid)
	})
	return err
}

// pickProfile prefers the exact SSID, then a loosely matching SSID, then a profile named like it.
func pickProfile(ps []profile, ssid string) (string, bool) {
	tests := []func(profile) bool{
		func(p profile) bool { return p.ssid == ssid },
		func(p profile) bool { return SameSSID(p.ssid, ssid) },
		func(p profile) bool { return p.ssid == "" && SameSSID(p.name, ssid) },
	}
	for _, match := range tests {
		for _, p := range ps {
			if match(p) {
				return p.name, true
			}
		}
	}
	return "", false
}

// SameSSID compares two network names the way a person would: ignoring case, outer spaces, and the curly
// apostrophe iPhones put in "Daniel’s iPhone". An empty name matches nothing.
func SameSSID(a, b string) bool {
	k := nameKey(a)
	return k != "" && k == nameKey(b)
}

func nameKey(s string) string {
	return strings.ToLower(strings.TrimSpace(nameNormalize.Replace(s)))
}

// ContainsSSID reports whether target matches any SSID in ssids, by SameSSID.
func ContainsSSID(ssids []string, target string) bool {
	for _, s := range ssids {
		if SameSSID(s, target) {
			return true
		}
	}
	return false
}

// PctToDbm approx: 100% -> -50dBm, minus 1dBm per 2%.
func PctToDbm(pct int) int {
	if pct <= 0 {
		return -100
	}
	return -50 - (100-pct)/2
}
