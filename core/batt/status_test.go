package batt

import "testing"

func TestFormatRemaining(t *testing.T) {
	if got := FormatRemaining(3*3600+42*60, false, false); got != "3h 42m" {
		t.Fatalf("got %q want 3h 42m", got)
	}
	if got := FormatRemaining(48*60, false, false); got != "48m" {
		t.Fatalf("got %q want 48m", got)
	}
	if got := FormatRemaining(100, true, false); got != "charging" {
		t.Fatalf("got %q want charging", got)
	}
	if got := FormatRemaining(100, false, true); got != "AC" {
		t.Fatalf("got %q want AC", got)
	}
	if got := FormatRemaining(-1, false, false); got != "—" {
		t.Fatalf("got %q want —", got)
	}
}

func TestReadLiveSmoke(t *testing.T) {
	st, err := Read()
	if err != nil {
		t.Fatalf("Read() failed: %v", err)
	}
	t.Logf("live battery: %+v", st)
	if st.Percent < 0 || st.Percent > 100 {
		t.Fatalf("unexpected percent %d", st.Percent)
	}
}
