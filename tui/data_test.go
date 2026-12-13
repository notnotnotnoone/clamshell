package tui

import (
	"strings"
	"testing"
)

func TestMaskWebhook(t *testing.T) {
	raw := "https://discord.com/api/webhooks/123456789/supersecrettoken"
	got := MaskWebhook(raw)
	if strings.Contains(got, "supersecrettoken") {
		t.Fatalf("webhook secret leaked in %q", got)
	}
	if !strings.HasPrefix(got, "https://discord.com/api/webhooks/") {
		t.Fatalf("unexpected masked prefix: %q", got)
	}
	if MaskWebhook("") != "" {
		t.Fatalf("expected empty mask for empty webhook")
	}
}

func TestDemoBackendTransitions(t *testing.T) {
	b := NewDemoBackend("normal")
	st := b.Status()
	if st.Mode != "normal" {
		t.Fatalf("got mode %q want normal", st.Mode)
	}
	if err := b.Enter(false); err != nil {
		t.Fatalf("Enter failed: %v", err)
	}
	if b.Status().Mode != "coma" {
		t.Fatalf("expected mode coma after Enter, got %q", b.Status().Mode)
	}
	v := b.InspectVitals(false)
	if len(v.Protected) == 0 || len(v.Frozen) == 0 {
		t.Fatalf("expected populated demo vitals, got %+v", v)
	}
	if err := b.Thaw(); err != nil {
		t.Fatalf("Thaw failed: %v", err)
	}
	if b.Status().Mode != "normal" {
		t.Fatalf("expected mode normal after Thaw, got %q", b.Status().Mode)
	}
}
