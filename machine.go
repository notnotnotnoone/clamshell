package main

import (
	"clamshell/core/auto"
	"clamshell/core/autostart"
	"clamshell/core/session"
)

// Everything that changes the machine goes through these, so that the end-to-end test can run real
// coma processes against a pretend one.
var (
	newEngine = func(path string) *session.Engine { return session.New(path, loadConfig().rules()) }
	newArmer  = func() *auto.Armer {
		return &auto.Armer{Path: dataPath("armed.json"), Power: lidPower{}, Lock: session.NamedLock(`Local\Clamshell.Armed`)}
	}
	requestLock       = session.NamedLock(`Local\Clamshell.Request`)
	autoEnabled       = autostart.Enabled
	setRecoverOnLogin = autostart.SetRecoverOnLogin
	powerDownNow      = goToSleep
)
