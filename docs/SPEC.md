# Clamshell — Backend Build Spec (Go, Phase 1)

> The first build plan, kept for history. Where it differs, `superpowers/specs/2026-12-24-auto-coma-design.md` and the code are right.

## 0. Stack / layout

Go 1.22+, `golang.org/x/sys/windows` only. Single `coma.exe`, zero deps.
ADR: `docs/adr/0001-go-for-backend.md`.

```
./main.go ./cmd/... ./core/... ./tui/... (Phase 2 stub)
./config.json (gitignored) ./config.example.json ./docs/PRD.md ./docs/SPEC.md
./CONTEXT.md (glossary only, no impl)
```

Phases: P1 backend (`enter/exit/status/thaw/dry-run/install-prompt/check`), P2 `tui` fire screen. TUI reads only `status --json` + calls P1 commands.

## 1. Config

`config.json` in repo root, gitignored. `config.example.json` committed.

```json
{
  "hotspotName": "Pixel_HS",
  "discordWebhook": "https://discord.com/api/webhooks/...",
  "weakDbm": -70,
  "loopSec": 30,
  "holdPingSec": 80,
  "zombieNormalSec": 180,
  "zombieDeepSec": 60,
  "batteryDeep": 20,
  "batteryCritical": 10,
  "cpuComa": 25,
  "cpuDeep": 15
}
```

`coma enter` fails clean if `hotspotName` empty. Secrets never logged.

## 2. State file

`./.coma-state.json` written BEFORE any freeze:

```json
{ "originalPlan": "<GUID>", "comaPlan": "<GUID>", "frozen": [1234], "mode": "coma", "at": "RFC3339" }
```

`exit/thaw/lid-open/Ctrl+C/crash-handler` → restore `originalPlan` via `powercfg /setactive`, `NtResumeProcess` all `frozen`, delete coma plan (`powercfg /delete`), keep state for debug. `coma thaw` works with no daemon running.

## 3. Power (Coma Switch)

On `enter`: `powercfg /list` parse → save GUID → `powercfg -duplicatescheme <GUID>` → name `Coma` → `powercfg /setactive coma` → set:
`standby-timeout-dc 0` (Never), `monitor-timeout-dc 1`, `lid-close-action 0` (Do Nothing), `processor-max 25` (15 in deep), `boost 0`.
Use `SetThreadExecutionState(ES_CONTINUOUS|ES_SYSTEM_REQUIRED)` while daemon runs.
On `exit/thaw`: restore GUID, delete Coma scheme. Parse defensively, unit-test parser.

## 4. Freezer

APIs: `NtSuspendProcess/NtResumeProcess` (ntdll), `SetProcessInformation(ProcessPowerThrottling)` EcoQoS fallback.

Eligibility per PID:
- SKIP if path under `C:\Windows\*`, owner SYSTEM, PID in {self, ancestors to root, idle/system}, or name in `neverFreeze = [dwm,sihost,csrss,services,lsass,wininit,svchost]`.
- SKIP if PID in Protected descendants in normal coma (own child tree via Toolhelp snapshot). In deep coma descendants allowed but throttled + reaped fast.
- Else FREEZE (suspend), record PID. Fragile Electron list → EcoQoS only, no suspend.
- `dry-run`: enumerate + print table, zero syscalls mutating.

Thaw order: resume PIDs reverse, restore CPU second, target <1s on lid-open.

Zombie reaper goroutine: every 30s, if `chrome/chromium/msedge --headless` or `node/vite/next` child of agent alive > `zombieNormalSec` (180) with no terminal activity → kill tree. In deep coma threshold 60s + EcoQoS first. Never kill Protected terminal/agent itself.

## 5. Lid + battery watchers

- Lid: `RegisterPowerSettingNotification(GUID_LIDSWITCH_STATE_CHANGE)`. Close → `enter` (if not already). Open → `thaw` + show TUI hint. Poll fallback every 10s via WMI if event misses.
- Battery: `GetSystemPowerStatus` every 60s. `<=batteryDeep` → set mode deep, `coma status` flips, warn agent log. `<=batteryCritical` → thaw + `shutdown /h` (hibernate); on failure, report it and try sleep, then display off. Lid-open anytime → thaw immediately.

Modes: `normal | coma | deep-coma | critical`. `coma check` alias to `coma status --json`.

## 6. Hotspot loop (single goroutine)

Every `loopSec` (30):
1. `netsh wlan show interfaces` → parse SSID + signal% → dBm approx (`100-50%` → `-50-(100-signal)/2`, clamp). `Test-Connection 1.1.1.1 -Count 1` (Go: ICMP/HTTP HEAD to 1.1.1.1).
2. Decide: healthy → silent. Weak (`dbm < weakDbm`) or 2x ping fail + `hotspot != connected` → if hotspot profile known: `netsh wlan connect name=<hotspotName>` → retry 30s. If hotspot not visible/known + semi-alive (still have net) + cooldown 10min passed → POST Discord once.
3. Hold: every `holdPingSec` (80) tiny HEAD to `http://1.1.1.1` to defeat 90s phone timeout. Skip if offline mode `coma enter --offline`.

Discord POST: `{"content":"TURN ON HOTSPOT — WiFi dying, need HS in ~60s"}` to webhook. Max 1/10min, never on healthy, log only. Test: `coma tui` → `[Send test buzz]`.

## 7. CLI

```
coma enter [--offline]   clone plan, freeze Bloat, start daemon loops
coma exit                thaw + restore + stop daemon
coma status [--json]     {mode,battery,frozen,hotspot,why}
coma check               alias, exit 0 always, human+agent readable
coma thaw                emergency resume all + restore plan, exit 0
coma dry-run             table PID/name/decision, no mutate
coma install-prompt --list | --agent <k> | --agent all-file-based | --uninstall
coma tui                 P2: Bubble Tea COMA screen (P1: prints status + hint)
```

Exit codes: 0 ok, 1 error with `why`. Deep coma never hard-blocks browser (discourage only): `check` prints `deep-coma: light browser only, close in 60s or reaped`.

## 8. install-prompt

Append snippet with managed block, backup `.bak`, idempotent:

```md
<!-- coma:start -->
Running lid-shut in Coma. Check coma status at end of each task. If coma: keep working heads-down, save often, queue questions, close browsers right after use. If deep-coma: text-only, 1 quick snap max then close, no dev servers, queue everything. Never wait for user in coma.
<!-- coma:end -->
```

Paths (Windows, verify during build, fallback to copy):
Claude `%USERPROFILE%\.claude\CLAUDE.md`, Codex `%USERPROFILE%\.codex\AGENTS.md`, OpenCode `%USERPROFILE%\.config\opencode\AGENTS.md`, Project `./AGENTS.md` (covers T3/OpenCode), Antigravity `%USERPROFILE%\.gemini\AGENTS.md`, OpenClaw `%USERPROFILE%\.openclaw\workspace\AGENTS.md`, Grok `%USERPROFILE%\.grok\AGENTS.md`, Copilot `%USERPROFILE%\.copilot\copilot-instructions.md`, Cline `%USERPROFILE%\Documents\Cline\Rules\coma.md` + `%USERPROFILE%\.agents\AGENTS.md`, Roo `%USERPROFILE%\.roo\rules\coma.md`, Aider `.aider.conf.yml` read hint, Continue `.continue\rules\coma.md`.

`--list` prints checklist JSON for TUI. Fail → `{ ok:false, error, fixPrompt }`, TUI `[Copy fix prompt]`. No auto-spawn v1.

## 9. Safety / testing (builder guardrails)

- Free: unit-test powercfg parser, ancestor whitelist, state read/write, dry-run output. Run freely.
- Lab rat: spawn own `notepad.exe`, suspend/resume/kill only it. Never touch real desktop.
- Human-only: real lid, real powercfg swap, real WiFi jump. Builder (agent) never runs these live; user runs 15s smoke after compile.

Never-touch list hard-coded + `--dry-run` required before first live `enter` in README demo.

## 10. Acceptance (P1 done)

- `go build -o coma.exe` zero deps, idle 0% CPU.
- `dry-run` lists Discord/Chrome as would-freeze, skips `C:\Windows`, self, ancestors.
- Lab-rat Notepad freeze/thaw passes.
- `enter` clones plan, caps CPU, freezes Bloat; `status --json` schema exact; `exit/thaw` restores GUID + resumes.
- Lid shut/open simulation via flag triggers enter/thaw <1s (real lid tested by human).
- Battery thresholds flip modes; 10% hibernates after thaw (mocked test + human confirm).
- Hotspot: weak signal triggers Discord POST once (mock server), reconnect cmd correct.
- `install-prompt --agent all-file-based` writes all present files with backup, `--list` JSON valid.
- No secrets in repo (`git status` clean except ignored `config.json`).
