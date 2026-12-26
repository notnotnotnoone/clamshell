package notify

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestSend(t *testing.T) {
	var got string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		buf := make([]byte, 512)
		n, _ := r.Body.Read(buf)
		got = string(buf[:n])
		w.WriteHeader(204)
	}))
	defer srv.Close()
	l := New(time.Second)
	l.Client = srv.Client()
	if err := l.Send(srv.URL, "TURN ON HOTSPOT"); err != nil {
		t.Fatal(err)
	}
	if len(got) == 0 {
		t.Fatal("empty body")
	}
}

func TestSendNon2xxReturnsError(t *testing.T) {
	for _, code := range []int{http.StatusTooManyRequests, http.StatusInternalServerError, http.StatusUnauthorized} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(code)
		}))
		l := New(time.Second)
		l.Client = srv.Client()
		err := l.Send(srv.URL, "ping")
		srv.Close()
		if err == nil {
			t.Fatalf("expected error for HTTP %d, got nil", code)
		}
	}
}

func TestSendIfAllowedDoesNotBurnCooldownOnFailure(t *testing.T) {
	var status atomic.Int32
	status.Store(http.StatusTooManyRequests)

	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(int(status.Load()))
	}))
	defer srv.Close()

	l := New(10 * time.Minute)
	l.Client = srv.Client()
	now := time.Now()

	sent, err := l.SendIfAllowed(now, srv.URL, "TURN ON HOTSPOT")
	if err == nil || sent {
		t.Fatalf("expected (false, err) on 429, got (%v, %v)", sent, err)
	}

	// Retry 10s later with 500: still allowed because cooldown wasn't burned.
	status.Store(http.StatusInternalServerError)
	sent, err = l.SendIfAllowed(now.Add(10*time.Second), srv.URL, "TURN ON HOTSPOT")
	if err == nil || sent {
		t.Fatalf("expected (false, err) on 500, got (%v, %v)", sent, err)
	}

	// Retry 20s later with 204: succeeds and burns cooldown.
	status.Store(http.StatusNoContent)
	sent, err = l.SendIfAllowed(now.Add(20*time.Second), srv.URL, "TURN ON HOTSPOT")
	if err != nil || !sent {
		t.Fatalf("expected (true, nil) on 204, got (%v, %v)", sent, err)
	}

	// Inside cooldown: skipped without hitting server.
	beforeHits := hits.Load()
	sent, err = l.SendIfAllowed(now.Add(1*time.Minute), srv.URL, "TURN ON HOTSPOT")
	if err != nil || sent {
		t.Fatalf("expected (false, nil) inside cooldown, got (%v, %v)", sent, err)
	}
	if hits.Load() != beforeHits {
		t.Fatal("expected no HTTP request while in cooldown")
	}

	// After cooldown: sends again.
	sent, err = l.SendIfAllowed(now.Add(11*time.Minute), srv.URL, "TURN ON HOTSPOT")
	if err != nil || !sent {
		t.Fatalf("expected (true, nil) after cooldown, got (%v, %v)", sent, err)
	}
}

func TestSendIfAllowedConcurrentSendsOnce(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		time.Sleep(20 * time.Millisecond)
		w.WriteHeader(204)
	}))
	defer srv.Close()
	l := New(time.Minute)
	now := time.Now()
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() { l.SendIfAllowed(now, srv.URL, "x") })
	}
	wg.Wait()
	if hits.Load() != 1 {
		t.Fatalf("%d posts, want 1", hits.Load())
	}
}

func TestRateLimitIsHonoured(t *testing.T) {
	for name, reply := range map[string]http.HandlerFunc{
		"header": func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Retry-After", "60")
			w.WriteHeader(429)
		},
		"body": func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(429)
			w.Write([]byte(`{"message":"slow down","retry_after":60.0}`))
		},
	} {
		srv := httptest.NewServer(reply)
		l, now := New(time.Minute), time.Now()
		_, err := l.SendIfAllowed(now, srv.URL, "x")
		var limited *RateLimitError
		if !errors.As(err, &limited) || limited.RetryAfter != time.Minute {
			t.Errorf("%s: got %v", name, err)
		}
		if _, err := l.SendIfAllowed(now.Add(59*time.Second), srv.URL, "x"); err != nil {
			t.Errorf("%s: posted before Discord allowed it: %v", name, err)
		}
		if _, err := l.SendIfAllowed(now.Add(61*time.Second), srv.URL, "x"); err == nil {
			t.Errorf("%s: did not try again", name)
		}
		srv.Close()
	}
}

func TestBadWebhooksAndSecretsStayOutOfErrors(t *testing.T) {
	const secret = "SECRETTOKEN"
	redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Location", "http://%zz"+r.URL.Path)
		w.WriteHeader(302)
	}))
	defer redirect.Close()
	closed := httptest.NewServer(http.NotFoundHandler())
	closed.Close()

	l := New(0)
	for webhook, want := range map[string]error{
		"":                                     ErrNoWebhook,
		"  ":                                   ErrNoWebhook,
		"discord.com/api/webhooks/1/" + secret: ErrBadWebhook,
		"http://discord.com/api/webhooks/1/" + secret:    ErrBadWebhook,
		"https:///api/webhooks/1/" + secret:              ErrBadWebhook,
		"https://discord.com/%zz/" + secret:              ErrBadWebhook,
		"https://discord.com/api/webhooks/1/\n" + secret: ErrBadWebhook,
		closed.URL + "/api/webhooks/1/" + secret:         nil,
		redirect.URL + "/api/webhooks/1/" + secret:       nil,
	} {
		err := l.Send(webhook, "x")
		if err == nil || want != nil && !errors.Is(err, want) {
			t.Errorf("%q: got %v, want %v", webhook, err, want)
		}
		if err != nil && strings.Contains(err.Error(), secret) {
			t.Errorf("error leaks the webhook: %v", err)
		}
	}
}
