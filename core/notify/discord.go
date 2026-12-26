// Package notify posts short alerts to a Discord webhook. The webhook URL is a secret, so no error returned
// from here contains any part of its path.
package notify

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

var (
	ErrNoWebhook  = errors.New("no Discord webhook configured")
	ErrBadWebhook = errors.New("the Discord webhook is not a valid https URL")
)

// RateLimitError is Discord's HTTP 429. RetryAfter is 0 when Discord did not say.
type RateLimitError struct{ RetryAfter time.Duration }

func (e *RateLimitError) Error() string {
	return fmt.Sprintf("discord webhook is rate limited (HTTP 429), retry after %s", e.RetryAfter)
}

// Limiter sends at most one alert per cooldown.
type Limiter struct {
	mu        sync.Mutex
	sending   bool
	notBefore time.Time
	Cooldown  time.Duration
	Client    *http.Client
}

func New(cooldown time.Duration) *Limiter {
	return &Limiter{Cooldown: cooldown, Client: &http.Client{Timeout: 10 * time.Second}}
}

// Send posts plain content right away, ignoring the cooldown, and returns an error on non-2xx.
func (l *Limiter) Send(webhook, content string) error {
	webhook = strings.TrimSpace(webhook)
	if webhook == "" {
		return ErrNoWebhook
	}
	u, err := url.Parse(webhook)
	if err != nil || !allowed(u) {
		return ErrBadWebhook
	}
	b, err := json.Marshal(map[string]string{"content": content})
	if err != nil {
		return err
	}
	req, err := http.NewRequest(http.MethodPost, webhook, bytes.NewReader(b))
	if err != nil {
		return ErrBadWebhook
	}
	req.Header.Set("Content-Type", "application/json")
	client := *l.Client
	// Discord never redirects; following one would drop the body or hand the secret to another host.
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := client.Do(req)
	if err != nil {
		return scrub(err, u)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	switch {
	case resp.StatusCode == http.StatusTooManyRequests:
		return &RateLimitError{retryAfter(resp.Header, body)}
	case resp.StatusCode < 200 || resp.StatusCode >= 300:
		return fmt.Errorf("discord webhook returned HTTP %d", resp.StatusCode)
	}
	return nil
}

// allowed accepts https anywhere, and plain http only on this machine.
func allowed(u *url.URL) bool {
	host := u.Hostname()
	ip := net.ParseIP(host)
	local := host == "localhost" || ip != nil && ip.IsLoopback()
	return host != "" && (u.Scheme == "https" || u.Scheme == "http" && local)
}

// scrub drops the URL that net/http puts in its errors, keeping the cause.
func scrub(err error, u *url.URL) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		err = ue.Err
	}
	if p := strings.Trim(u.Path, "/"); p != "" && strings.Contains(err.Error(), p) {
		return errors.New("discord webhook request failed")
	}
	return fmt.Errorf("discord webhook request failed: %w", err)
}

func retryAfter(h http.Header, body []byte) time.Duration {
	secs, err := strconv.ParseFloat(h.Get("Retry-After"), 64)
	if err != nil {
		var b struct {
			RetryAfter float64 `json:"retry_after"`
		}
		_ = json.Unmarshal(body, &b)
		secs = b.RetryAfter
	}
	// Bounded so a bad value cannot silence alerts for the rest of the session.
	return time.Duration(min(max(secs, 0), 3600) * float64(time.Second))
}

// SendIfAllowed sends content unless an alert went out within the cooldown, another send is in progress, or
// Discord asked to wait. A failed delivery does not use up the cooldown.
func (l *Limiter) SendIfAllowed(now time.Time, webhook, content string) (bool, error) {
	l.mu.Lock()
	if l.sending || now.Before(l.notBefore) {
		l.mu.Unlock()
		return false, nil
	}
	l.sending = true
	l.mu.Unlock()

	err := l.Send(webhook, content)

	l.mu.Lock()
	defer l.mu.Unlock()
	l.sending = false
	var limited *RateLimitError
	switch {
	case err == nil:
		l.notBefore = now.Add(l.Cooldown)
	case errors.As(err, &limited):
		l.notBefore = now.Add(limited.RetryAfter)
	}
	return err == nil, err
}
