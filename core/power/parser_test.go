package power

import (
	"strings"
	"testing"
)

func TestParseList(t *testing.T) {
	out := "Existing Power Schemes (* Active)\n" +
		"-----------------------------------\n" +
		"Power Scheme GUID: 381b4222-f694-41f0-9685-ff5bb260df2e  (Balanced) *\n" +
		"Power Scheme GUID: 8c5e7fda-e8bf-4a96-9a85-a6e23a8c635c  (High performance)\n" +
		"Power Scheme GUID: a1841308-3541-4fab-bc81-f71556f20b4a  (Power saver)\n"
	plans := ParseList(out)
	if len(plans) != 3 {
		t.Fatalf("want 3, got %d", len(plans))
	}
	if got := Active(plans); got != "381b4222-f694-41f0-9685-ff5bb260df2e" {
		t.Fatalf("active = %q", got)
	}
	if !strings.Contains(plans[0].Name, "Balanced") {
		t.Fatalf("name = %q", plans[0].Name)
	}
}

func TestParseListEmpty(t *testing.T) {
	if got := ParseList(""); len(got) != 0 {
		t.Fatalf("want 0, got %d", len(got))
	}
	if got := Active(nil); got != "" {
		t.Fatalf("want empty, got %q", got)
	}
}

func TestParseDuplicateSchemeOutput(t *testing.T) {
	out := "Power Scheme GUID: 9F4E2A10-1234-5678-9ABC-DEF012345678  (Balanced)\r\n"
	plans := ParseList(out)
	if len(plans) != 1 {
		t.Fatalf("want 1 plan, got %d", len(plans))
	}
	if plans[0].GUID != "9f4e2a10-1234-5678-9abc-def012345678" {
		t.Fatalf("guid = %q", plans[0].GUID)
	}
	if plans[0].Name != "Balanced" {
		t.Fatalf("name = %q", plans[0].Name)
	}
	if plans[0].Active {
		t.Fatalf("expected Active=false for duplicate output")
	}
}
