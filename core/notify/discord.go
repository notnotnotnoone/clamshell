package notify

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"sync"
	"time"
)

// Limiter sends max 1 Discord POST per cooldown, never on healthy.
type Limiter struct {
	mu       sync.Mutex
	lastSent time.Time
	Cooldown time.Duration
	Client   *http.Client
}

func New(cooldown time.Duration) *Limiter {
	return &Limiter{Cooldown: cooldown, Client: &http.Client{Timeout: 10 * time.Second}}
}

// ShouldSend reports whether a notify decision may fire now.
func (l *Limiter) ShouldSend(now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !l.lastSent.IsZero() && now.Sub(l.lastSent) < l.Cooldown {
		return false
	}
	l.lastSent = now
	return true
}

// Send posts plain content to webhook and returns an error on non-2xx HTTP status.
func (l *Limiter) Send(webhook, content string) error {
	b, err := json.Marshal(map[string]string{"content": content})
	if err != nil {
		return err
	}
	req, err := http.NewRequest("POST", webhook, bytes.NewReader(b))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := l.Client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("discord webhook returned HTTP %d (%s)", resp.StatusCode, resp.Status)
	}
	return nil
}

// SendIfAllowed sends content if the cooldown has elapsed, recording lastSent
// only if Send succeeds so failed deliveries do not burn the cooldown window.
func (l *Limiter) SendIfAllowed(now time.Time, webhook, content string) (bool, error) {
	l.mu.Lock()
	if !l.lastSent.IsZero() && now.Sub(l.lastSent) < l.Cooldown {
		l.mu.Unlock()
		return false, nil
	}
	l.mu.Unlock()

	if err := l.Send(webhook, content); err != nil {
		return false, err
	}

	l.mu.Lock()
	l.lastSent = now
	l.mu.Unlock()
	return true, nil
}
