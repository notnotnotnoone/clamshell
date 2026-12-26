package main

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"strings"
	"time"

	"clamshell/core/autostart"
	"clamshell/core/freeze"
	"clamshell/core/session"
)

// This file is how commands and the app talk to the host.

// Signals a host listens for.
const (
	sigEnter  = "Enter"
	sigThaw   = "Thaw"
	sigStop   = "Stop"
	sigReload = "Reload"
)

// enterRequest asks for Coma. It is a file that is taken exactly once: by the host, which then
// enters, or by a thaw, which cancels it. The Enter signal only says "look", so one that arrives
// late or twice can never bring Coma back after a thaw.
type enterRequest struct {
	ID      string    `json:"id"`
	Offline bool      `json:"offline"`
	At      time.Time `json:"at"`
}

type enterResult struct {
	IDs []string `json:"ids"`
	Err string   `json:"err,omitempty"`
}

// A request older than this was left by a crash. Nobody is waiting for it any more.
const requestLife = time.Minute

func requestPath() string     { return dataPath("enter-request.json") }
func enterResultPath() string { return dataPath("enter-result.json") }
func hostIDPath() string      { return dataPath("host.json") }

func withRequests(f func()) {
	release, err := requestLock(3 * time.Second)
	if err != nil {
		logf("request lock: %v", err)
	} else {
		defer release()
	}
	f()
}

func readRequest() (r enterRequest, ok bool) {
	b, err := os.ReadFile(requestPath())
	return r, err == nil && json.Unmarshal(b, &r) == nil && r.ID != ""
}

func removeRequest() error {
	err := os.Remove(requestPath())
	for try := 0; err != nil && !errors.Is(err, os.ErrNotExist) && try < 20; try++ {
		time.Sleep(25 * time.Millisecond) // antivirus may hold a new file for a moment
		err = os.Remove(requestPath())
	}
	return err
}

// postRequest joins a request that nobody took yet, so that both commands get the answer.
func postRequest(offline bool) (id string, err error) {
	withRequests(func() {
		r := enterRequest{ID: rand.Text(), Offline: offline, At: time.Now()}
		if old, ok := readRequest(); ok {
			r.ID = old.ID
		}
		b, _ := json.Marshal(r)
		id, err = r.ID, writeFile(requestPath(), b)
	})
	return id, err
}

func takeRequest() (r enterRequest, ok bool) {
	withRequests(func() { r, ok = takeLocked() })
	return r, ok
}

func takeLocked() (enterRequest, bool) {
	r, ok := readRequest()
	if !ok {
		return r, false
	}
	if err := removeRequest(); err != nil {
		logf("take request: %v", err)
		return r, false
	}
	age := time.Since(r.At)
	return r, age > -requestLife && age < requestLife
}

func cancelRequest() {
	withRequests(func() {
		if r, ok := takeLocked(); ok {
			answer([]string{r.ID}, session.ErrAborted)
		}
	})
}

func requestWaits(id string) (waits bool) {
	withRequests(func() {
		r, ok := readRequest()
		waits = ok && r.ID == id
	})
	return waits
}

func answer(ids []string, result error) {
	if len(ids) == 0 {
		return
	}
	r := enterResult{IDs: ids}
	if result != nil {
		r.Err = result.Error()
	}
	b, _ := json.Marshal(r)
	if err := writeFile(enterResultPath(), b); err != nil {
		logf("answer enter: %v", err)
	}
}

func readAnswer(id string) (result error, ok bool) {
	var r enterResult
	b, err := os.ReadFile(enterResultPath())
	if err != nil || json.Unmarshal(b, &r) != nil || !slices.Contains(r.IDs, id) {
		return nil, false
	}
	switch {
	case r.Err == "":
		return nil, true
	case strings.Contains(r.Err, session.ErrAborted.Error()):
		return session.ErrAborted, true
	}
	return errors.New(r.Err), true
}

func spawnHost() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	_, err = autostart.SpawnHidden(exe, "host")
	return err
}

// ensureAutoHost starts the helper if Auto is on and it is missing.
func ensureAutoHost() {
	if !autoEnabled() || autostart.HostRunning() {
		return
	}
	if err := spawnHost(); err != nil {
		logf("start host: %v", err)
		return
	}
	for start := time.Now(); !autostart.HostRunning() && time.Since(start) < 3*time.Second; {
		time.Sleep(20 * time.Millisecond)
	}
}

// tellHost signals the host, and waits for one that is still starting. A host that is gone needs
// no telling.
func tellHost(sig string) error {
	for start := time.Now(); ; time.Sleep(25 * time.Millisecond) {
		err := autostart.Signal(sig)
		switch {
		case !errors.Is(err, autostart.ErrNoListener):
			return err
		case !autostart.HostRunning():
			return nil
		case time.Since(start) > 5*time.Second:
			return errors.New("the background helper does not respond")
		}
	}
}

// requestEnter has the host enter Coma, starting one if needed, and waits for the outcome.
func requestEnter(offline bool) error {
	if err := os.MkdirAll(dataDir(), 0o755); err != nil {
		return err
	}
	healLeftovers()
	id, err := postRequest(offline)
	if err != nil {
		return err
	}
	for range 2 {
		var answered bool
		if answered, err = askHost(id); answered {
			return err
		}
		logf("enter: %v, stopping the host", err)
		if stopErr := stopHost(); stopErr != nil {
			err = stopErr
			break
		}
		if !requestWaits(id) {
			break // asking again could bring Coma back after a thaw
		}
	}
	// Whoever gave up must not find itself in Coma later.
	withRequests(func() {
		if r, ok := readRequest(); ok && r.ID == id {
			_ = removeRequest()
		}
	})
	ensureAutoHost()
	return err
}

func askHost(id string) (answered bool, err error) {
	const (
		untilTaken    = 15 * time.Second
		untilAnswered = 40 * time.Second // the host may first have to clean up an old session
		askAgain      = time.Second
	)
	silent := errors.New("the background helper does not respond, run `coma thaw` and try again")
	var asked time.Time
	for start := time.Now(); ; time.Sleep(50 * time.Millisecond) {
		if result, ok := readAnswer(id); ok {
			return true, result
		}
		waits, running := requestWaits(id), autostart.HostRunning()
		switch {
		case waits && time.Since(start) > untilTaken:
			return false, silent
		case waits && time.Since(asked) > askAgain:
			asked = time.Now()
			if running {
				_ = autostart.Signal(sigEnter) // one that is still starting looks by itself
			} else if err := spawnHost(); err != nil {
				return true, err
			}
		case !waits && !running:
			if result, ok := readAnswer(id); ok {
				return true, result
			}
			healLeftovers()
			return true, errors.New("the background helper stopped while entering Coma, try again")
		case !waits && time.Since(start) > untilAnswered:
			// The answer may just not have reached the disk.
			if _, active := newEngine(statePath()).Current(); active {
				return true, nil
			}
			return false, silent
		}
	}
}

// requestThaw cancels an enter that waits, tells the host, so that it does not enter again at once,
// and thaws right here, so that it works without a host or with one that hangs.
func requestThaw() (session.Report, error) {
	cancelRequest()
	early := autostart.Signal(sigThaw)
	e := newEngine(statePath())
	rep, err := e.Thaw()
	healLeftovers()
	if early != nil {
		if err := tellHost(sigThaw); err != nil {
			logf("thaw: %v", err)
		}
	}
	if err != nil {
		return rep, err // the thaw at next login stays as a last resort
	}
	for start := time.Now(); ; time.Sleep(25 * time.Millisecond) {
		if _, active := e.Current(); !active {
			break
		}
		if time.Since(start) > 10*time.Second {
			return rep, errors.New("Coma came back, run `coma thaw` again")
		}
	}
	if !autostart.HostRunning() {
		err = newArmer().Disarm()
	}
	return rep, errors.Join(err, setRecoverOnLogin("", false))
}

// stopHost ends the host after it cleaned up, or by force if it hangs.
func stopHost() error {
	gone := func(wait time.Duration) bool {
		for start := time.Now(); autostart.HostRunning(); time.Sleep(50 * time.Millisecond) {
			if time.Since(start) > wait {
				return false
			}
		}
		return true
	}
	if gone(0) {
		return nil
	}
	_ = tellHost(sigStop)
	if gone(15 * time.Second) {
		return nil
	}
	var id freeze.ProcID
	if b, err := os.ReadFile(hostIDPath()); err == nil && json.Unmarshal(b, &id) == nil && id.Created != 0 && freeze.Alive(id) {
		if p, err := os.FindProcess(id.PID); err == nil {
			_ = p.Kill()
			_ = p.Release()
		}
	}
	if !gone(5 * time.Second) {
		return errors.New("the background helper does not stop, sign out and in again")
	}
	healLeftovers()
	return newArmer().Disarm()
}

// setAuto turns the one switch that matters on or off, now and for every later login.
func setAuto(on bool) error {
	if !on {
		if err := autostart.Disable(); err != nil {
			return err
		}
		if err := tellHost(sigReload); err != nil { // a running Coma stays until it is thawed
			return err
		}
		if autostart.HostRunning() {
			return nil // it gives the lid action back before it leaves
		}
		return newArmer().Disarm()
	}
	healLeftovers() // the copy that gets installed would not find those of an old version
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	dst, err := autostart.Install(exe)
	if dst == "" {
		return err
	}
	if err != nil {
		logf("install: %v", err) // only PATH failed, and Auto works without it
	}
	was := autoEnabled()
	if err := autostart.Enable(dst); err != nil {
		return err
	}
	if err := startAutoHost(dst); err != nil {
		if !was {
			err = errors.Join(err, autostart.Disable())
		}
		return err
	}
	if err := refreshPrompts(); err != nil {
		logf("refresh prompts: %v", err)
	}
	return nil
}

func startAutoHost(exe string) error {
	if _, active := newEngine(statePath()).Current(); active && autostart.HostRunning() {
		return tellHost(sigReload)
	}
	// A running host may be an older version.
	if err := stopHost(); err != nil {
		return err
	}
	if _, err := autostart.SpawnHidden(exe, "host", "--auto"); err != nil {
		return err
	}
	for start := time.Now(); time.Since(start) < 10*time.Second; time.Sleep(50 * time.Millisecond) {
		if autostart.HostRunning() {
			return nil
		}
	}
	return errors.New("the background helper did not start, try again")
}
