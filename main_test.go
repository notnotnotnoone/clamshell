package main

import (
	"bytes"
	"encoding/json"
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
	c, err := loadConfigFrom(filepath.Join(dir, "missing.json"))
	if err != nil {
		t.Fatal(err)
	}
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
	c, _ = loadConfigFrom(partialPath)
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
	c, err = loadConfigFrom(badPath)
	if err == nil {
		t.Fatal("a typo in the config must be reported")
	}
	if !reflect.DeepEqual(c, want) {
		t.Fatalf("malformed config = %+v, want %+v", c, want)
	}
}

func TestConfigSurvivesBadInput(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	// loopSec -1 used to crash the daemon while everything was frozen; the BOM comes from Notepad.
	raw := "\xef\xbb\xbf" + `{"hotspotName":"HS","loopSec":-1,"holdPingSec":-5,"cpuComa":900,"batteryCritical":30,"batteryDeep":20}`
	if err := os.WriteFile(path, []byte(raw), 0600); err != nil {
		t.Fatal(err)
	}
	c, err := loadConfigFrom(path)
	if err != nil {
		t.Fatal(err)
	}
	if c.HotspotName != "HS" || c.LoopSec < 1 || c.HoldPingSec < 1 || c.CPUComa != 100 || c.BatteryDeep < c.BatteryCritical {
		t.Fatalf("not made safe: %+v", c)
	}
}

func TestSaveConfigKeepsBrokenOriginal(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", "config.json")
	if err := saveConfig(path, Config{HotspotName: "a", NeverFreeze: []string{"obs"}}); err != nil {
		t.Fatal(err)
	}
	if c, err := loadConfigFrom(path); err != nil || c.HotspotName != "a" || len(c.NeverFreeze) != 1 {
		t.Fatalf("round trip: %+v %v", c, err)
	}
	if err := os.WriteFile(path, []byte(`{"hotspotName":"typo"`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := saveConfig(path, Config{HotspotName: "b"}); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(path + ".bad"); err != nil || !strings.Contains(string(b), "typo") {
		t.Fatalf("original lost: %q %v", b, err)
	}
}

func TestAdoptLegacyConfigOnce(t *testing.T) {
	dir := t.TempDir()
	from, to := filepath.Join(dir, "old.json"), filepath.Join(dir, "data", "config.json")
	adoptLegacyConfig(from, to) // nothing there
	if err := os.WriteFile(from, []byte(`{"hotspotName":"old"}`), 0600); err != nil {
		t.Fatal(err)
	}
	adoptLegacyConfig(from, to)
	if err := saveConfig(to, Config{HotspotName: "new"}); err != nil {
		t.Fatal(err)
	}
	adoptLegacyConfig(from, to)
	if c, _ := loadConfigFrom(to); c.HotspotName != "new" {
		t.Fatalf("legacy config came back: %+v", c)
	}
}

func TestBuildStatus(t *testing.T) {
	f := state.File{Mode: "coma", Frozen: make([]freeze.ProcID, 2), Throttled: make([]freeze.Throttled, 1)}
	if st := buildStatus(f, false, 84, "off", false); st.Mode != "normal" || st.Frozen != 0 || !strings.Contains(st.Why, "coma on") {
		t.Fatalf("a dead session must read as normal: %+v", st)
	}
	if st := buildStatus(f, true, 84, "ok", true); st.Mode != "coma" || st.Frozen != 2 || st.Battery != 84 || st.Hotspot != "ok" {
		t.Fatalf("coma: %+v", st)
	}
	f.Mode = "deep-coma"
	if st := buildStatus(f, true, 15, "ok", true); st.Mode != "deep-coma" || !strings.Contains(st.Why, "60s") {
		t.Fatalf("deep: %+v", st)
	}
}

func TestStatusJSONContract(t *testing.T) {
	t.Setenv("COMA_HOME", t.TempDir())
	var out bytes.Buffer
	if code := run([]string{"check"}, &out, io.Discard); code != 0 {
		t.Fatalf("exit code %d", code)
	}
	var got map[string]any
	if err := json.Unmarshal(out.Bytes(), &got); err != nil {
		t.Fatalf("%v in %q", err, out.String())
	}
	for _, key := range []string{"mode", "battery", "frozen", "hotspot", "why"} {
		if _, ok := got[key]; !ok {
			t.Errorf("missing %q", key)
		}
	}
	if got["mode"] != "normal" {
		t.Errorf("mode = %v", got["mode"])
	}
}

func TestPrintDryRun(t *testing.T) {
	var out bytes.Buffer
	printDryRun(&out, []proc.Verdict{
		{Info: proc.Info{Name: "msedge.exe"}, Decision: freeze.Freeze, Why: "idle"},
		{Info: proc.Info{Name: "msedge.exe"}, Decision: freeze.Freeze, Why: "idle"},
		{Info: proc.Info{Name: "claude.exe"}, Decision: freeze.Skip, Why: "agent"},
	}, true)
	for _, want := range []string{"FREEZE (2)", "2x msedge.exe", "SLOW DOWN (0)", "LEAVE ALONE (1)", "enters Coma"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("missing %q in:\n%s", want, out.String())
		}
	}
}

func TestUnknownCommandShowsHelp(t *testing.T) {
	var errOut bytes.Buffer
	if code := run([]string{"entr"}, io.Discard, &errOut); code != 1 || !strings.Contains(errOut.String(), "coma on") {
		t.Fatalf("code=%d out=%q", code, errOut.String())
	}
}

func TestInstallPromptDeterministicAndRoundTrip(t *testing.T) {
	dir := t.TempDir()
	paths := map[string]string{
		"zeta":  filepath.Join(dir, "z", "AGENTS.md"),
		"alpha": filepath.Join(dir, "a", "CLAUDE.md"),
		"mid":   filepath.Join(dir, "m", "RULES.md"),
	}

	for _, p := range paths { // "all" skips agents without a folder
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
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
}

func TestFlagsAreCheckedBeforeAnythingRuns(t *testing.T) {
	t.Setenv("COMA_HOME", t.TempDir())
	for _, args := range [][]string{{"enter", "--help"}, {"uninstall", "-h"}, {"on", "--help"}} {
		var out bytes.Buffer
		if code := run(args, &out, io.Discard); code != 0 || !strings.Contains(out.String(), "coma thaw") {
			t.Errorf("%v: code=%d out=%q", args, code, out.String())
		}
	}
	for _, args := range [][]string{{"enter", "--dryrun"}, {"status", "--jsn"}, {"on", "--x"}} {
		var errOut bytes.Buffer
		if code := run(args, io.Discard, &errOut); code != 1 || !strings.Contains(errOut.String(), args[1]) {
			t.Errorf("%v: code=%d err=%q", args, code, errOut.String())
		}
	}
}
