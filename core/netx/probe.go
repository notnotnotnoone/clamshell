package netx

import (
	"context"
	"net"
	"net/http"
	"time"
)

// Some networks block 1.1.1.1 or everything but web traffic, so one unreachable address proves nothing.
// The last entry is what Windows itself probes, and captive portals answer for it.
var probeTargets = []string{"1.1.1.1:80", "8.8.8.8:443", "www.msftconnecttest.com:80"}

var holdURLs = []string{"http://1.1.1.1/", "http://www.msftconnecttest.com/connecttest.txt"}

// holdClient bypasses any configured proxy, since the point is traffic over the hotspot itself. It opens a
// fresh connection each time and does not follow redirects, so a ping stays a few hundred bytes.
var holdClient = &http.Client{
	Transport:     &http.Transport{DisableKeepAlives: true},
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

// Alive reports whether anything on the internet (or a captive portal) answers within timeout.
func Alive(timeout time.Duration) bool {
	_, ok := PingMS(timeout)
	return ok
}

// PingMS connects to all probe targets at once and returns the fastest connect time in ms.
func PingMS(timeout time.Duration) (int, bool) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	start := time.Now()
	results := make(chan bool, len(probeTargets))
	for _, addr := range probeTargets {
		go func() {
			var d net.Dialer
			c, err := d.DialContext(ctx, "tcp", addr)
			if err == nil {
				c.Close()
			}
			results <- err == nil
		}()
	}
	for range probeTargets {
		if <-results {
			return max(1, int(time.Since(start).Milliseconds())), true
		}
	}
	return 0, false
}

// HoldPing sends a tiny HTTP request to keep a phone hotspot from idling out. timeout covers all attempts.
func HoldPing(timeout time.Duration) bool {
	for _, url := range holdURLs {
		if head(url, timeout/time.Duration(len(holdURLs))) {
			return true
		}
	}
	return false
}

func head(url string, timeout time.Duration) bool {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, url, nil)
	if err != nil {
		return false
	}
	resp, err := holdClient.Do(req)
	if err != nil {
		return false
	}
	resp.Body.Close()
	return true
}
