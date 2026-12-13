package main

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"clamshell/core/freeze"
	"clamshell/core/proc"
	"clamshell/core/prompt"
	"clamshell/core/state"
)

func TestLoadConfigDefaultsAndOverrides(t *testing.T) {
	dir := t.TempDir()

	// Missing file returns all defaults.
	c := loadConfigFrom(filepath.Join(dir, "missing.json"))
	want := Config{
		WeakDbm:         -70,
		LoopSec:         30,
		HoldPingSec:     80,
		ZombieNormalSec: 180,
		ZombieDeepSec:   60,
		BatteryDeep:     20,
		BatteryCritical: 10,
		CPUComa:         25,
		CPUDeep:         15,
	}
	if !reflect.DeepEqual(c, want) {
		t.Fatalf("missing config = %+v, want %+v", c, want)
	}

	// Partial JSON fills missing/zero numeric fields with defaults.
	partialPath := filepath.Join(dir, "partial.json")
	if err := os.WriteFile(partialPath, []byte(`{"hotspotName":"PhoneHS","loopSec":45,"cpuDeep":12}`), 0600); err != nil {
		t.Fatal(err)
	}
	c = loadConfigFrom(partialPath)
	if c.HotspotName != "PhoneHS" || c.LoopSec != 45 || c.CPUDeep != 12 {
		t.Fatalf("overrides not preserved: %+v", c)
	}
	if c.WeakDbm != -70 || c.HoldPingSec != 80 || c.ZombieNormalSec != 180 || c.ZombieDeepSec != 60 || c.BatteryDeep != 20 || c.BatteryCritical != 10 || c.CPUComa != 25 {
		t.Fatalf("zero defaults not filled: %+v", c)
	}

	// Malformed JSON falls back to defaults without panicking.
	badPath := filepath.Join(dir, "bad.json")
	if err := os.WriteFile(badPath, []byte(`{"hotspotName":`), 0600); err != nil {
		t.Fatal(err)
	}
	c = loadConfigFrom(badPath)
	if !reflect.DeepEqual(c, want) {
		t.Fatalf("malformed config = %+v, want %+v", c, want)
	}
}

func TestBuildStatusModesAndHotspotPreservesWhy(t *testing.T) {
	dir := t.TempDir()
	stPath := filepath.Join(dir, ".coma-state.json")
	cfgPath := filepath.Join(dir, "config.json")

	bat := func() int { return 84 }
	netFn := func() (string, int, error) { return "HomeWiFi", 80, nil }

	// Normal (no state file).
	st := buildStatus(stPath, cfgPath, bat, netFn)
	if st.Mode != "normal" || st.Battery != 84 || st.Frozen != 0 || st.Hotspot != "unknown" {
		t.Fatalf("unexpected normal status: %+v", st)
	}
	if st.Why != "daemon not running (enter --live to start)" {
		t.Fatalf("unexpected normal why: %q", st.Why)
	}

	// Config exists: updates Hotspot without clobbering Why.
	if err := os.WriteFile(cfgPath, []byte(`{"hotspotName":"Pixel_HS"}`), 0600); err != nil {
		t.Fatal(err)
	}
	st = buildStatus(stPath, cfgPath, bat, netFn)
	if !strings.Contains(st.Hotspot, "want=Pixel_HS") || !strings.Contains(st.Hotspot, "ssid=HomeWiFi") {
		t.Fatalf("expected hotspot info, got %q", st.Hotspot)
	}
	if st.Why != "daemon not running (enter --live to start)" {
		t.Fatalf("config presence clobbered Why: %q", st.Why)
	}

	// Coma state active.
	if err := state.Write(stPath, state.File{
		OriginalPlan: "orig-guid",
		ComaPlan:     "coma-guid",
		Frozen:       []int{101, 102},
		Throttled:    []int{201},
		DaemonPID:    9999,
		Mode:         "coma",
	}); err != nil {
		t.Fatal(err)
	}
	st = buildStatus(stPath, cfgPath, bat, netFn)
	if st.Mode != "coma" || st.Frozen != 2 || st.Why != "coma active (pid=9999, throttled=1)" {
		t.Fatalf("unexpected coma status: %+v", st)
	}

	// Deep-coma state active.
	if err := state.Write(stPath, state.File{
		OriginalPlan: "orig-guid",
		ComaPlan:     "coma-guid",
		Frozen:       []int{101},
		Mode:         "deep-coma",
	}); err != nil {
		t.Fatal(err)
	}
	st = buildStatus(stPath, cfgPath, bat, netFn)
	if st.Mode != "deep-coma" || st.Why != "deep-coma: light browser only, close in 60s or reaped" {
		t.Fatalf("unexpected deep-coma status: %+v", st)
	}
}

func TestCheckEnterPreconditions(t *testing.T) {
	dir := t.TempDir()
	stPath := filepath.Join(dir, ".coma-state.json")

	if err := checkEnterPreconditions(Config{HotspotName: ""}, false, stPath); err == nil {
		t.Fatal("expected error when hotspotName empty without --offline")
	}
	if err := checkEnterPreconditions(Config{HotspotName: ""}, true, stPath); err != nil {
		t.Fatalf("expected --offline to allow empty hotspotName, got: %v", err)
	}
	if err := checkEnterPreconditions(Config{HotspotName: "Pixel_HS"}, false, stPath); err != nil {
		t.Fatalf("expected valid config without state to pass, got: %v", err)
	}

	if err := state.Write(stPath, state.File{OriginalPlan: "a", ComaPlan: "b", Mode: "coma"}); err != nil {
		t.Fatal(err)
	}
	err := checkEnterPreconditions(Config{HotspotName: "Pixel_HS"}, false, stPath)
	if err == nil || !strings.Contains(err.Error(), "already in coma mode") {
		t.Fatalf("expected double-enter guard error, got: %v", err)
	}
}

func TestBuildDryRunRowsSingleSnapshot(t *testing.T) {
	procs := []proc.Info{
		{PID: 100, PPID: 4, Name: "explorer.exe", ExePath: `C:\Windows\explorer.exe`},
		{PID: 200, PPID: 100, Name: "pwsh.exe", ExePath: `C:\Program Files\PowerShell\7\pwsh.exe`},
		{PID: 300, PPID: 200, Name: "coma.exe", ExePath: `C:\projects\clamshell\coma.exe`},
		{PID: 301, PPID: 200, Name: "node.exe", ExePath: `C:\Program Files\nodejs\node.exe`},
		{PID: 400, PPID: 100, Name: "chrome.exe", ExePath: `C:\Program Files\Google\Chrome\Application\chrome.exe`},
		{PID: 500, PPID: 100, Name: "Discord.exe", ExePath: `C:\Users\u\AppData\Local\Discord\Discord.exe`},
	}
	rows := buildDryRunRows(procs, 300)
	byPID := make(map[int]dryRunRow, len(rows))
	for _, r := range rows {
		byPID[r.pid] = r
	}

	if byPID[300].dec != freeze.Skip {
		t.Fatalf("self should be skipped: %+v", byPID[300])
	}
	if byPID[200].dec != freeze.Skip {
		t.Fatalf("ancestor should be skipped: %+v", byPID[200])
	}
	if byPID[301].dec != freeze.Skip || byPID[301].why != "protected descendant" {
		t.Fatalf("child under shell root should be protected descendant: %+v", byPID[301])
	}
	if byPID[400].dec != freeze.Freeze {
		t.Fatalf("unrelated chrome under explorer should freeze: %+v", byPID[400])
	}
	if byPID[500].dec != freeze.Throttle {
		t.Fatalf("Discord should throttle: %+v", byPID[500])
	}
}

func TestInstallPromptDeterministicAndRoundTrip(t *testing.T) {
	dir := t.TempDir()
	paths := map[string]string{
		"zeta":  filepath.Join(dir, "z", "AGENTS.md"),
		"alpha": filepath.Join(dir, "a", "CLAUDE.md"),
		"mid":   filepath.Join(dir, "m", "RULES.md"),
	}

	list := buildPromptList(paths)
	if len(list) != 3 || list[0].Agent != "alpha" || list[1].Agent != "mid" || list[2].Agent != "zeta" {
		t.Fatalf("expected alphabetically sorted list, got %+v", list)
	}
	if list[0].Installed || list[1].Installed || list[2].Installed {
		t.Fatalf("expected none installed initially: %+v", list)
	}

	if rc := runInstallPrompt([]string{"--agent", "alpha"}, paths); rc != 0 {
		t.Fatalf("install single agent failed with %d", rc)
	}
	if !prompt.IsInstalled(paths["alpha"]) {
		t.Fatal("expected alpha prompt installed")
	}

	if rc := runInstallPrompt([]string{"--agent", "all-file-based"}, paths); rc != 0 {
		t.Fatalf("install all-file-based failed with %d", rc)
	}
	list = buildPromptList(paths)
	for _, item := range list {
		if !item.Installed {
			t.Fatalf("expected %s installed", item.Agent)
		}
	}

	if rc := runInstallPrompt([]string{"--uninstall"}, paths); rc != 0 {
		t.Fatalf("uninstall failed with %d", rc)
	}
	list = buildPromptList(paths)
	for _, item := range list {
		if item.Installed {
			t.Fatalf("expected %s uninstalled", item.Agent)
		}
	}
}

func TestParseTUIFlags(t *testing.T) {
	if got := parseDemoFlag([]string{"--demo", "coma"}); got != "coma" {
		t.Fatalf("got %q want coma", got)
	}
	if got := parseDemoFlag([]string{"--demo=deep-coma"}); got != "deep-coma" {
		t.Fatalf("got %q want deep-coma", got)
	}
	if got := parseDemoFlag(nil); got != "" {
		t.Fatalf("got %q want empty", got)
	}
}

func TestScrubWebhookErrAndTestDiscordBuzzMasksSecret(t *testing.T) {
	const secret = "super-secret-token-999"
	const webhook = "http://[::1]:badport/api/webhooks/123456/" + secret

	err := scrubWebhookErr(errors.New("Post \""+webhook+"\": dial tcp"), webhook)
	if err == nil {
		t.Fatal("expected error")
	}
	if strings.Contains(err.Error(), secret) {
		t.Fatalf("scrubbed error leaked secret: %q", err.Error())
	}
	if !strings.Contains(err.Error(), "••••") {
		t.Fatalf("expected masked token in error: %q", err.Error())
	}

	var b prodTUIBackend
	buzzErr := b.TestDiscordBuzz(webhook)
	if buzzErr == nil {
		t.Fatal("expected error for invalid webhook URL")
	}
	if strings.Contains(buzzErr.Error(), secret) {
		t.Fatalf("TestDiscordBuzz leaked secret in error: %q", buzzErr.Error())
	}
	if !strings.Contains(buzzErr.Error(), "••••") {
		t.Fatalf("expected masked token in TestDiscordBuzz error: %q", buzzErr.Error())
	}
}

func TestThawStateToQuietWriter(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing-state.json")
	var out, errOut bytes.Buffer
	if code := thawStateTo(missing, 1234, &out, &errOut); code != 0 {
		t.Fatalf("got exit code %d, want 0", code)
	}
	if !strings.Contains(out.String(), "no state") {
		t.Fatalf("expected output written to provided writer, got %q", out.String())
	}
	if code := thawStateTo(missing, 1234, io.Discard, io.Discard); code != 0 {
		t.Fatalf("got exit code %d with io.Discard, want 0", code)
	}
}


