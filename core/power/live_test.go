package power

import "testing"

// Pins LIDACTION to the value `powercfg /qh SCHEME_CURRENT SUB_BUTTONS` reports.
// A wrong GUID makes Tune return early, skipping boost-off and the CPU throttle.
func TestLidActionGUID(t *testing.T) {
	const want = "5ca83367-6e45-459f-a27b-476b1d01c936"
	if lidActionGUID != want {
		t.Fatalf("lidActionGUID = %s, want %s", lidActionGUID, want)
	}
}
