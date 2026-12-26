package main

import (
	"fmt"
	"os"
	"sync"
	"time"
)

func logPath() string { return dataPath("host.log") }

var (
	logMu      sync.Mutex
	lastConfig string
)

// logf appends to host.log. The host has no window, so this is the only trace it leaves.
func logf(format string, args ...any) {
	logMu.Lock()
	defer logMu.Unlock()
	if os.MkdirAll(dataDir(), 0o755) != nil {
		return
	}
	f, err := os.OpenFile(logPath(), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	fmt.Fprintf(f, "%s [%d] %s\n", time.Now().Format("2006-01-02 15:04:05"), os.Getpid(), fmt.Sprintf(format, args...))
}

// configWarning logs a config problem once, because the host reads the config every few seconds.
func configWarning(err error) {
	logMu.Lock()
	repeated := lastConfig == err.Error()
	lastConfig = err.Error()
	logMu.Unlock()
	if !repeated {
		logf("config: %v", err)
	}
}

func trimLog() {
	if st, err := os.Stat(logPath()); err == nil && st.Size() > 1<<20 {
		_ = os.Rename(logPath(), logPath()+".1")
	}
}
