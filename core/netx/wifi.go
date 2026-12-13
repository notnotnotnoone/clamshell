package netx

import (
	"net"
	"net/http"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var sigRe = regexp.MustCompile(`(?i)signal\s*:\s*(\d+)\s*%`)

// ParseInterfaces extracts the active SSID and signal percentage from
// `netsh wlan show interfaces` output.
func ParseInterfaces(out string) (ssid string, pct int) {
	for _, line := range strings.Split(out, "\n") {
		key, val, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		k := strings.TrimSpace(strings.ToUpper(key))
		if k == "SSID" && ssid == "" {
			ssid = strings.TrimSpace(val)
		}
	}
	m := sigRe.FindStringSubmatch(out)
	if len(m) == 2 {
		pct, _ = strconv.Atoi(m[1])
		return ssid, pct
	}
	return ssid, 0
}

// ParseNetworks extracts deduplicated non-empty visible SSIDs from
// `netsh wlan show networks` output.
func ParseNetworks(out string) []string {
	var ssids []string
	seen := make(map[string]bool)
	for _, line := range strings.Split(out, "\n") {
		key, val, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		k := strings.TrimSpace(strings.ToUpper(key))
		if k != "SSID" && !strings.HasPrefix(k, "SSID ") {
			continue
		}
		name := strings.TrimSpace(val)
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		ssids = append(ssids, name)
	}
	return ssids
}

// SignalPct parses `netsh wlan show interfaces` for current SSID signal %.
func SignalPct() (ssid string, pct int, err error) {
	out, e := exec.Command("netsh", "wlan", "show", "interfaces").CombinedOutput()
	if e != nil && len(out) == 0 {
		return "", 0, e
	}
	ssid, pct = ParseInterfaces(string(out))
	return ssid, pct, nil
}

// ScanVisible runs `netsh wlan show networks` and returns visible SSIDs.
func ScanVisible() ([]string, error) {
	out, err := exec.Command("netsh", "wlan", "show", "networks").CombinedOutput()
	if err != nil && len(out) == 0 {
		return nil, err
	}
	return ParseNetworks(string(out)), nil
}

// ParseProfiles extracts deduplicated saved Wi-Fi profile names from
// `netsh wlan show profiles` output.
func ParseProfiles(out string) []string {
	var names []string
	seen := make(map[string]bool)
	for _, line := range strings.Split(out, "\n") {
		key, val, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		if !strings.Contains(strings.ToLower(key), "profile") {
			continue
		}
		name := strings.TrimSpace(val)
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		names = append(names, name)
	}
	return names
}

// ListAllWiFi merges the active SSID, all currently visible networks, and all saved
// Windows Wi-Fi profiles into a single deduplicated list.
func ListAllWiFi() []string {
	var out []string
	seen := make(map[string]bool)
	add := func(name string) {
		n := strings.TrimSpace(name)
		if n == "" {
			return
		}
		k := strings.ToLower(n)
		if seen[k] {
			return
		}
		seen[k] = true
		out = append(out, n)
	}
	if ssid, _, err := SignalPct(); err == nil {
		add(ssid)
	}
	if vis, err := ScanVisible(); err == nil {
		for _, s := range vis {
			add(s)
		}
	}
	if b, err := exec.Command("netsh", "wlan", "show", "profiles").CombinedOutput(); err == nil || len(b) > 0 {
		for _, p := range ParseProfiles(string(b)) {
			add(p)
		}
	}
	return out
}

// ContainsSSID reports whether target matches any SSID in ssids (case-insensitive, trimmed).
func ContainsSSID(ssids []string, target string) bool {
	t := strings.TrimSpace(target)
	if t == "" {
		return false
	}
	for _, s := range ssids {
		if strings.EqualFold(strings.TrimSpace(s), t) {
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

// Alive dials 1.1.1.1:80 with timeout. Tiny, no download.
func Alive(timeout time.Duration) bool {
	c, err := net.DialTimeout("tcp", "1.1.1.1:80", timeout)
	if err != nil {
		return false
	}
	c.Close()
	return true
}

// HoldPing sends an HTTP HEAD request to http://1.1.1.1 with timeout to keep
// mobile hotspots alive past idle timeouts.
func HoldPing(timeout time.Duration) bool {
	client := &http.Client{Timeout: timeout}
	req, err := http.NewRequest(http.MethodHead, "http://1.1.1.1", nil)
	if err != nil {
		return false
	}
	resp, err := client.Do(req)
	if err != nil {
		return false
	}
	resp.Body.Close()
	return true
}

// Connect asks Windows to join a saved profile.
func Connect(ssid string) error {
	return exec.Command("netsh", "wlan", "connect", "name="+ssid).Run()
}
