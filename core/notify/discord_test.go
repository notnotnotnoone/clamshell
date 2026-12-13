package notify

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestCooldown(t *testing.T) {
	l := New(10 * time.Minute)
	now := time.Now()
	if !l.ShouldSend(now) {
		t.Fatal("first should send")
	}
	if l.ShouldSend(now.Add(time.Minute)) {
		t.Fatal("second inside cooldown should not send")
	}
	if !l.ShouldSend(now.Add(11 * time.Minute)) {
		t.Fatal("after cooldown should send")
	}
}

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
