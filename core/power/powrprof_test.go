package power

import (
	"sync"
	"testing"
)

//go:noinline
func atDepth(n int, f func()) byte {
	var pad [64]byte
	if n == 0 {
		f()
		return pad[0]
	}
	pad[n%len(pad)] = atDepth(n-1, f)
	return pad[(n+1)%len(pad)]
}

// A fresh goroutine has a small stack that moves when it grows. Windows must
// never be handed an address on it.
func TestCallSurvivesStackGrowth(t *testing.T) {
	if testing.Short() {
		t.Skip("thousands of live, read-only power queries")
	}
	var wg sync.WaitGroup
	for i := range 4000 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			atDepth(i%100, func() {
				if _, err := (winPower{}).active(); err != nil {
					t.Errorf("depth %d: %v", i%100, err)
				}
			})
		}()
		if i%8 == 7 {
			wg.Wait()
		}
	}
	wg.Wait()
}
