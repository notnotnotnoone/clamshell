package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/windows"

	"clamshell/core/auto"
	"clamshell/core/autostart"
	"clamshell/core/batt"
	"clamshell/core/freeze"
	"clamshell/core/host"
	"clamshell/core/lid"
	"clamshell/core/notify"
	"clamshell/core/power"
	"clamshell/core/proc"
)

type lidPower struct{}

func (lidPower) ActiveGUID() (string, error)                { return power.ActiveGUID() }
func (lidPower) LidAction(g string) (uint32, uint32, error) { return power.LidAction(g) }
func (lidPower) SetLidAction(g string, ac, dc uint32) error { return power.SetLidAction(g, ac, dc) }
func (lidPower) Lookup(guid string) (exists, coma bool, err error) {
	plans, err := power.List()
	if err != nil {
		return false, false, err
	}
	for _, p := range plans {
		if strings.EqualFold(p.GUID, guid) {
			return true, power.IsComa(p), nil
		}
	}
	return false, false, nil
}

// cmdHost runs the host in this process. There is only ever one.
func cmdHost() int {
	release, ok, err := autostart.AcquireHost()
	if err != nil || !ok {
		logf("host not started, another one runs=%v err=%v", !ok, err)
		return 0
	}
	defer release()
	trimLog()
	autostart.Cleanup()
	healLeftovers()

	self, err := freeze.Identify(os.Getpid())
	if err != nil {
		logf("host: %v", err)
		return 1
	}
	_ = os.MkdirAll(dataDir(), 0o755)
	if b, err := json.Marshal(self); err == nil {
		_ = writeFile(hostIDPath(), b)
	}
	defer os.Remove(hostIDPath())
	exe, _ := os.Executable()
	if _, err := autostart.SpawnHidden(exe, "guard", strconv.Itoa(self.PID), strconv.FormatUint(self.Created, 10)); err != nil {
		logf("no guard: %v", err)
	}

	var awake host.Awake
	var asked []string // requests taken and not answered yet
	h := &host.Host{
		Hold: newArmer(),
		Settings: func() host.Settings {
			c := loadConfig()
			return host.Settings{CPUComa: c.CPUComa, CPUDeep: c.CPUDeep, BatteryDeep: c.BatteryDeep, BatteryCritical: c.BatteryCritical}
		},
		Auto:     autoEnabled,
		LidOpen:  func() (bool, bool) { return false, false },
		Ack:      func() {},
		Battery:  batt.Quick,
		External: lid.ExternalDisplay,
		Agents: func() (bool, error) {
			procs, err := proc.List()
			return proc.HasAgent(procs), err
		},
		KeepAwake: func(on bool) {
			if err := awake.Set(on); err != nil {
				logf("keep awake=%v: %v", on, err)
			}
		},
		KeepDisplay: func(on bool) error { return awake.SetDisplay(on) },
		Saver:       batt.Saver,
		RecoverOnLogin: func(on bool) {
			if err := setRecoverOnLogin(exe, on); err != nil {
				logf("thaw at next login=%v: %v", on, err)
			}
		},
		PowerDown:  func(critical bool, action uint32) { go powerDownNow(critical, action) },
		Background: func(ctx context.Context, offline bool, deep func() bool) { background(ctx, self.PID, offline, deep) },
		TakeRequest: func() (offline, ok bool) {
			r, ok := takeRequest()
			if ok {
				asked = append(asked, r.ID)
			}
			return r.Offline, ok
		},
		EnterResult: func(err error) { answer(asked, err); asked = nil },
		Log:         logf,
	}
	e := newEngine(statePath())
	e.Abort = h.Aborted
	h.Session = e

	for name, ch := range map[string]*<-chan struct{}{
		sigEnter: &h.EnterReq, sigThaw: &h.ThawReq, sigStop: &h.StopReq, sigReload: &h.ReloadReq,
	} {
		c, stop, err := autostart.Listen(name)
		if err != nil {
			logf("listen: %v", err)
			continue
		}
		defer stop()
		*ch = c
	}
	if w, err := lid.Start(); err != nil {
		logf("lid watcher: %v", err)
	} else {
		defer w.Stop()
		h.Lid, h.LidOpen, h.Ack = w.Events(), w.LidOpen, w.Ack
	}

	logf("host started")
	h.Run()
	logf("host stopped")
	return 0
}

func background(ctx context.Context, self int, offline bool, deep func() bool) {
	c := loadConfig()
	seconds := func(n int) time.Duration { return time.Duration(n) * time.Second }
	if !offline {
		go host.HoldNetwork(ctx, host.Network{
			Hotspot: c.HotspotName, Webhook: c.DiscordWebhook, WeakDbm: c.WeakDbm,
			LoopEvery: seconds(c.LoopSec), HoldEvery: seconds(c.HoldPingSec),
		}, logf)
	}
	host.Reap(ctx, self, func() time.Duration {
		if deep() {
			return seconds(c.ZombieDeepSec)
		}
		return seconds(c.ZombieNormalSec)
	}, logf)
}

// cmdGuard waits for a host to end and cleans up what it could not, such as after a kill.
func cmdGuard(args []string) int {
	if len(args) != 2 {
		return 1
	}
	pid, err1 := strconv.Atoi(args[0])
	created, err2 := strconv.ParseUint(args[1], 10, 64)
	if err1 != nil || err2 != nil {
		return 1
	}
	began := time.Now()
	code := waitExit(freeze.ProcID{PID: pid, Created: created})
	if code != 0 {
		logf("host %d died with code %d, cleaning up", pid, code)
	}
	// Restarting one that dies at once would never end.
	restart := code != 0 && time.Since(began) > time.Minute
	for wait := time.Second; wait < 5*time.Minute; wait *= 2 {
		if autostart.HostRunning() {
			return 0 // a new host heals by itself
		}
		_, err := newEngine(statePath()).Recover()
		if err = errors.Join(err, newArmer().Disarm()); err == nil {
			break
		}
		logf("clean up after host %d: %v", pid, err)
		time.Sleep(wait)
	}
	if restart {
		ensureAutoHost()
	}
	return 0
}

func waitExit(id freeze.ProcID) (code uint32) {
	h, err := windows.OpenProcess(windows.SYNCHRONIZE|windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(id.PID))
	if err != nil {
		return 1
	}
	defer windows.CloseHandle(h)
	if !freeze.Alive(id) {
		return 1
	}
	_, _ = windows.WaitForSingleObject(h, windows.INFINITE)
	if windows.GetExitCodeProcess(h, &code) != nil {
		return 1
	}
	return code
}

func goToSleep(critical bool, action uint32) {
	steps := []powerStep{{"sleep", suspend}, {"display off", displayOff}}
	report := func(msg string) { logf("%s", msg) }
	switch {
	case critical:
		steps, report = criticalSteps(), criticalReporter(loadConfig().DiscordWebhook)
	case action == auto.LidHibernate || action == auto.LidShutdown:
		// Never shut down for the user here: unsaved work would be lost.
		steps = append([]powerStep{{"hibernate", runShut}}, steps...)
	}
	if err := powerDown(steps, report); err != nil {
		logf("could not sleep, the battery is draining: %v", err)
	}
}

// criticalReporter logs and, since the lid is likely shut, tells Discord.
func criticalReporter(webhook string) func(string) {
	return func(msg string) {
		msg = "critical battery: " + msg
		logf("%s", msg)
		if webhook == "" {
			return
		}
		// No cooldown: an earlier hotspot notice must not swallow this one.
		if err := notify.New(0).Send(webhook, msg); err != nil {
			logf("discord: %v", err)
		}
	}
}

// hidden keeps a console program from flashing a window when the host starts it.
func hidden(cmd *exec.Cmd) *exec.Cmd {
	cmd.SysProcAttr = &windows.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
	return cmd
}
