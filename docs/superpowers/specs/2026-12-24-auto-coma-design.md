# Auto Coma: close the lid and it just works

## Goal

1. **Zero-effort use.** Run `coma on` once. From then on closing the lid on battery while a coding agent is
   running enters Coma Mode, and opening it thaws. Nothing to launch, no hotspot required.
2. **Never stuck.** Every change Coma makes can be undone by any later `coma` process, after a crash, a kill, a
   closed terminal, or a reboot.

## What was actually broken

Proven by the System log (UserModePowerService event 12) on 2026-12-18:

- A thaw raced a running enter. Coma was re-activated after the restore, so its scheme could not be deleted.
- The next `enter` read the active plan (Coma) as the "original". Its thaw then "restored" Coma. The machine
  stayed on the Coma plan for five days.

Found in the code:

- `powercfg ... scheme_current` writes caps to whatever plan is active, so a race can permanently cap the user's own plan.
- `thaw` kills the daemon last, and never lifts the Job Object CPU cap. Discord/Slack/Spotify stay at 20% of one
  core until they are restarted. Affinity and priority are inherited by children, which are never restored.
- Frozen PIDs are only saved after the whole freeze loop, so a crash in the middle loses them.
- The daemon shares the TUI's console: closing that terminal kills it with apps still frozen. Only Ctrl+C is handled.
- Slow `netsh`/network calls run in the same loop as lid events, so opening the lid can do nothing for many seconds.
- After a reboot or crash `enter` says "already in coma mode" and `status` still says coma.
- `loopSec: -1` in the config panics the daemon. Critical battery sleeps the laptop even when it is charging.
- The reaper kills any `node.exe` or `chrome.exe` under an agent after 3 minutes, including MCP servers and the
  user's own browser.
- Shells, `node`, terminals (Warp) and VPN clients are treated as Bloat.

## Architecture

One long-lived **host** process owns Coma. Everything else (CLI, TUI) talks to it.

- `coma host --auto`: started at login by `coma on`. Hidden. Watches the lid.
- `coma host`: the same process, started by `coma enter` when none is running. Without Auto it leaves after the thaw.
  Detached from the terminal and from the job of the tool that started it.
- `coma guard <pid>`: tiny watcher that cleans up if the host is killed.
- Named mutex `Local\Clamshell.Host` = single host. Named events `Local\Clamshell.Enter` and `Local\Clamshell.Thaw`.
- Named mutex `Local\Clamshell.State` guards enter/thaw/recover across processes.
- Data lives in `%LOCALAPPDATA%\Clamshell` (`COMA_HOME` overrides it): `state.json`, `armed.json`, `config.json`, `host.log`.

### Invariants

1. Write the undo record to disk BEFORE making the change it undoes (per process, not per batch).
2. Never write power settings through `scheme_current`. Always name the GUID.
3. A Coma plan is never recorded as the original plan.
4. Thaw is idempotent, works from any process, and keeps the undo record for anything that failed.
5. Identify a process by PID **and** creation time.
6. Nothing that can block (network, netsh, HTTP) runs on the loop that handles lid events.
7. Child processes started by a hidden host never flash a console window (`CREATE_NO_WINDOW`).
8. When unsure whether a process matters, leave it running.

## Package contracts

Signatures are fixed so packages can be built in parallel. Adding helpers is fine.

### core/power

Use `powrprof.dll` directly rather than parsing localized `powercfg` text.

```go
type Plan struct { GUID, Name string; Active bool }
func List() ([]Plan, error)
func ActiveGUID() (string, error)
func Clone(srcGUID, name string) (string, error)
func Activate(guid string) error                       // reads back and errors if it did not stick
func Delete(guid string) error                         // refuses the active plan
func TuneComa(guid string, cpuMax int) error           // writes to guid only; does NOT activate
func SetCPUMax(guid string, cpuMax int) error          // DC; re-applies only if guid is the active plan
func LidAction(guid string) (ac, dc uint32, err error)
func SetLidAction(guid string, ac, dc uint32) error    // re-applies only if guid is active
func IsComa(p Plan) bool
func PickOriginal(plans []Plan, preferred string) string // never a Coma plan; preferred, else Balanced, else first non-Coma
func Heal(preferred string) (changed bool, err error)  // leave Coma if active, then delete every leftover Coma clone
```

Existing `CPULoadPct`, `ReadMemory` etc. in metrics.go stay.

### core/freeze

```go
type ProcID struct { PID int `json:"pid"`; Created uint64 `json:"created"`; Name string `json:"name,omitempty"` }
type Throttled struct { ProcID; Priority uint32 `json:"priority"`; Affinity uint64 `json:"affinity"` }
func Identify(pid int) (ProcID, error)      // Created = creation FILETIME as uint64
func Alive(id ProcID) bool                  // same PID AND same Created (Created 0 = legacy record, match PID only)
func Suspend(id ProcID) error
func Resume(id ProcID) error                // nil when the process is gone or the PID was reused
func Capture(id ProcID) (Throttled, error)  // read originals without changing anything
func ApplyThrottle(t Throttled) error       // EcoQoS + idle priority + single E-core, no Job Object
func Unthrottle(t Throttled) error          // nil when gone; also restores descendants that inherited the pin
```

The Job Object is removed: a cap on a closed job cannot be lifted by another process. The `Decision` constants
keep their names (`Freeze`, `Throttle`, `Skip`), which is why the function is called `ApplyThrottle`.
`eligibility.go` (`Proc`, `Decide`, `IsAgent`) belongs to the proc owner, see below.

### core/proc and core/freeze/eligibility.go

```go
type Info struct {
    PID, PPID int; Name, ExePath string
    Created uint64; Session uint32; CmdLine string; Console bool; CPU time.Duration
}
type Verdict struct { Info; Decision freeze.Decision; Why string }
type Rules struct { NeverFreeze, AlwaysFreeze []string }  // from config, exe names
func List() ([]Info, error)
func Classify(procs []Info, selfPID int, r Rules) []Verdict  // the single place eligibility is decided
func HasAgent(procs []Info) bool                             // a real coding agent is running
```

### core/reaper

```go
type Candidate struct { proc.Info; IsSelf, IsAncestor, IsChild, ParentAlive bool }
func (r *Reaper) Tick(now time.Time, c []Candidate, threshold time.Duration) []Candidate
func KillTree(id freeze.ProcID) error
```

Only idle, automation-launched headless browsers are reaped. Never `node`, never a normal browser.

### core/lid

```go
type Kind int
const ( LidClosed Kind = iota+1; LidOpened; UserBack; PowerSource; Suspending; Resumed; SessionEnding )
type Event struct { Kind Kind; Initial bool }  // Initial: the state Windows reports at registration
func Start() (*Watcher, error)
func NewSimulated() (*Watcher, chan<- Event)
func (w *Watcher) Events() <-chan Event        // state-changing events are never dropped
func (w *Watcher) LidOpen() (open, known bool)
func (w *Watcher) Stop()
func ExternalDisplay() bool                    // an active non-internal display
```

`UserBack` = the screen woke from off while the lid was open the whole time, and there was a key press or touch since.
Windows also lights the screen for notifications.

### core/netx, core/hotspot, core/notify

Existing exported functions keep their signatures, never block longer than a few seconds, and never flash a window. New:

```go
func hotspot.Health(target, ssid string, pct int, visible bool, weakDbm int) string // "ok" | "weak" | "missing" | "off"
```

### core/state and core/session

```go
// state
type File struct {
    Version int; OriginalPlan, ComaPlan string
    Frozen []freeze.ProcID; Throttled []freeze.Throttled
    Host freeze.ProcID; Boot string; Mode, At, Trigger string
}
func Write(path string, f File) error   // atomic + fsync, retries sharing violations
func Read(path string) (File, error)    // accepts the old format (frozen/throttled as []int, daemonPid)

// session
type Power interface { List; ActiveGUID; Clone; Activate; Delete; TuneComa; SetCPUMax; Heal }  // as core/power
type Freezer interface { Suspend; Resume; Capture; ApplyThrottle; Unthrottle; Alive }          // as core/freeze
type Engine struct {
    Path string; Power Power; Freezer Freezer
    Classify func() ([]proc.Verdict, error)
    Boot func() string; Now func() time.Time; Self freeze.ProcID
    Lock func(timeout time.Duration) (release func(), err error)
}
func New(path string, rules proc.Rules) *Engine                 // real dependencies
type Report struct { Frozen, Throttled int; Warnings []string }
func (e *Engine) Enter(cpuMax int, trigger string) (Report, error)
func (e *Engine) Thaw() (Report, error)                         // also heals power when there is no state file
func (e *Engine) SetDeep(deep bool, cpuMax int) error
func (e *Engine) Current() (f state.File, active bool)          // active=false when the host is dead or from another boot
func (e *Engine) Recover() (healed bool, err error)             // thaw if state exists but its host is dead/other boot
```

### core/auto (pure policy) and core/autostart

```go
// auto: no syscalls, table-tested
type Input struct { LidOpen, LidKnown, OnAC, ExternalDisplay, AgentRunning, InComa bool; Trigger string; Battery, Critical int }
func ShouldArm(in Input) bool    // hold lid action at "do nothing" so Windows does not sleep first
func ShouldEnter(in Input) bool
type Armed struct { Plan string; AC, DC uint32 }
type Armer struct { Path string; Power LidPower }  // persists originals before changing them
func (a *Armer) Sync(want bool) error              // follows plan switches; idempotent
func (a *Armer) Disarm() error

// autostart
func Enabled() bool
func Enable(exe string) error       // HKCU Run, via `conhost.exe --headless` so no window appears
func Disable() error
func SetRecoverOnLogin(exe string, on bool) error  // HKCU RunOnce `coma thaw`, covers a reboot while in Coma
func Install(srcExe string) (dstExe string, err error)  // copy to %LOCALAPPDATA%\Programs\Clamshell, add to user PATH
func SpawnHidden(exe string, args ...string) (pid int, err error)
// IPC
func AcquireHost() (release func(), ok bool, err error)
func HostRunning() bool
func Signal(name string) error; func Listen(name string) (<-chan struct{}, func(), error)  // "Enter", "Thaw", "Stop"
```

### tui

`Backend` gains `AutoEnabled() bool` and `SetAuto(on bool) error`. `StatusSnapshot` gains `Auto bool` and `AgentRunning bool`.

## Auto rules

| Situation | Result |
| :--- | :--- |
| Lid closes, on battery, agent running | Enter Coma |
| Lid closes, on battery, no agent | Normal Windows behaviour (sleep) |
| Lid closes, plugged in | Leave alone |
| Lid closed with an external display active | Leave alone (docked desk use) |
| Charger or display unplugged while the lid is closed, agent running | Enter Coma |
| Battery at or below critical and not charging | Never enter; if in Coma, thaw and sleep |
| Lid opens, or an external display is connected | Thaw |
| Entered by hand with the lid open | Stay until the lid opens again, the screen wakes, or thaw |
| Thawed by hand while the lid stays closed | Do not re-enter until the next lid close |

## Testing limits

Agents must not run anything that changes the developer's live machine: no live enter, thaw, plan switch or
lid-setting write, no Run key or PATH edits, no freezing or killing of processes they did not start. Use fakes, a
temp `COMA_HOME`, a throwaway registry subkey under `HKCU\Software\ClamshellTest`, and self-spawned lab-rat processes.

## Changes after the adversarial review

- **Enter requests are taken once.** `enter-request.json` is taken by the host, which then enters, or by a thaw, which
  cancels it. Before, a repeated `Enter` signal could arrive after a thaw and bring Coma back.
- **The host does not leave with a thaw unfinished**, and clears a record that names itself. The guard retries too.
- **`armed.json` has a cross-process lock**, or two processes at login could lose the user's lid setting.
- **Enter fails if the plan cannot be told to stay awake**, instead of letting the agent stop minutes later.
- **Browsers are slowed (EcoQoS only), never frozen.** Relaunching a frozen browser kills it, and agents drive them.
- **Antigravity counts as working for 30 minutes** after its last conversation activity.
- **`powrprof` calls use `go:uintptrescapes`.** Without it Windows sometimes wrote to a stack that had moved.

Known limits: a Modern Standby laptop without hibernation cannot be put to sleep on command, so after a critical battery
or when no agent is left it sleeps on its own timer. Agents inside WSL are not seen. A waiting CLI agent counts as running.
