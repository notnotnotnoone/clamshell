// Package lid watches the laptop lid, screen, power source, sleep and session
// end through one hidden window.
package lid

import (
	"sync"
	"time"
)

// Windows kills a process that sits on WM_ENDSESSION for about 5 seconds.
const sessionHold = 4 * time.Second

// Watcher reports changes on Events. Use Start or NewSimulated.
type Watcher struct {
	events chan Event
	wake   chan struct{} // buffered 1: queue or ended changed
	quit   chan struct{} // closed by Stop
	ack    chan struct{} // buffered 1
	hold   time.Duration
	stop   sync.Once
	wg     sync.WaitGroup

	mu    sync.Mutex
	state state
	queue []Event
	ended bool    // the source is gone; deliver what is queued, then close
	hwnd  uintptr // 0 unless the window is pumping messages

	// Window thread only.
	lidNotify uintptr
}

func newWatcher(hold time.Duration) *Watcher {
	w := &Watcher{
		events: make(chan Event),
		wake:   make(chan struct{}, 1),
		quit:   make(chan struct{}),
		ack:    make(chan struct{}, 1),
		hold:   hold,
	}
	w.wg.Add(1)
	go w.deliver()
	return w
}

// Start begins watching. The current lid state and power source arrive shortly
// after as events with Initial set.
//
// Receivers must answer SessionEnding with Ack, or logoff waits 4 seconds.
func Start() (*Watcher, error) {
	return start(sessionHold)
}

// NewSimulated returns a Watcher fed by the returned channel instead of
// Windows. Events pass through unfiltered and LidOpen follows them. Closing the
// channel ends the watcher once everything sent has been received.
func NewSimulated() (*Watcher, chan<- Event) {
	in := make(chan Event, 16)
	w := newWatcher(sessionHold)
	w.wg.Add(1)
	go func() {
		defer w.wg.Done()
		defer w.finish()
		for {
			select {
			case ev, ok := <-in:
				if !ok {
					return
				}
				w.apply(func(s *state) Event {
					if ev.Kind == LidClosed || ev.Kind == LidOpened {
						s.lid(ev.Kind == LidOpened)
					}
					return ev
				})
			case <-w.quit:
				return
			}
		}
	}()
	return w, in
}

// Events never drops a change, however slowly it is read. It is closed after
// Stop, or if the hidden window dies.
func (w *Watcher) Events() <-chan Event {
	return w.events
}

// LidOpen returns the latest lid state, which can be newer than the last event
// received. known is false until Windows reports it, and stays false on
// machines without a lid.
func (w *Watcher) LidOpen() (open, known bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.state.lidOpen, w.state.lidKnown
}

// Ack tells Windows that the work for SessionEnding is done. The process can be
// terminated at any moment after this, so call it last.
func (w *Watcher) Ack() {
	select {
	case w.ack <- struct{}{}:
	default:
	}
}

// Stop ends the watcher and waits for it. It also releases a pending
// SessionEnding, like Ack. Safe to call more than once.
func (w *Watcher) Stop() {
	w.stop.Do(func() {
		close(w.quit)
		w.mu.Lock()
		if w.hwnd != 0 {
			procPostMessageW.Call(w.hwnd, wmStop, 0, 0)
		}
		w.mu.Unlock()
	})
	w.wg.Wait()
}

// apply runs a state change and queues its event as one step.
func (w *Watcher) apply(change func(*state) Event) {
	w.mu.Lock()
	defer w.mu.Unlock()
	ev := change(&w.state)
	if ev.Kind == 0 {
		return
	}
	// PowerSource only means "look again", so a run of them collapses. A loose
	// charger must not grow the queue while the receiver is busy.
	if n := len(w.queue); n > 0 && ev.Kind == PowerSource && w.queue[n-1].Kind == PowerSource {
		w.queue[n-1].Initial = w.queue[n-1].Initial && ev.Initial
		return
	}
	w.queue = append(w.queue, ev)
	w.signal()
}

func (w *Watcher) finish() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.ended = true
	w.hwnd = 0
	w.signal()
}

func (w *Watcher) signal() {
	select {
	case w.wake <- struct{}{}:
	default:
	}
}

func (w *Watcher) next() (ev Event, ok, ended bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.queue) == 0 {
		return Event{}, false, w.ended
	}
	ev = w.queue[0]
	w.queue = w.queue[1:]
	return ev, true, false
}

// deliver moves events from the queue to the channel, so that a slow receiver
// never blocks the window thread.
func (w *Watcher) deliver() {
	defer w.wg.Done()
	defer close(w.events)
	for {
		ev, ok, ended := w.next()
		if ended {
			return
		}
		if !ok {
			select {
			case <-w.wake:
			case <-w.quit:
				return
			}
			continue
		}
		select {
		case w.events <- ev:
		case <-w.quit:
			return
		}
	}
}

// endSession reports SessionEnding and blocks until it is acknowledged.
func (w *Watcher) endSession() {
	select {
	case <-w.ack: // left over from an earlier, unasked Ack
	default:
	}
	w.apply(func(*state) Event { return Event{Kind: SessionEnding} })
	t := time.NewTimer(w.hold)
	defer t.Stop()
	select {
	case <-w.ack:
	case <-t.C:
	case <-w.quit:
	}
}
