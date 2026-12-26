<div align="center">

# Clamshell

**Windows lid-shut companion that keeps your coding agent alive on battery while everything else sleeps.**

[![Platform: Windows](https://img.shields.io/badge/Windows-10%20%7C%2011-0078D6?style=flat-square&logo=windows&logoColor=white)](#quick-start)
[![Built with Go](https://img.shields.io/badge/Go-1.26-00ADD8?style=flat-square&logo=go&logoColor=white)](#quick-start)
[![Single Binary](https://img.shields.io/badge/Single%20Binary-coma.exe-111827?style=flat-square)](#commands)

[How It Works](#how-coma-mode-works) · [Benchmarks](#benchmarks) · [The TUI](#the-tui) · [Quick Start](#quick-start) · [Agent Hook](#agent-integration-coma-check) · [Commands](#commands) · [Safety](#safety)

<br />

<img src="docs/assets/clamshell-hero.png" alt="Clamshell TUI in Normal Mode" width="880" />

</div>

> [!NOTE]
> **Windows-only, single Go binary (`coma.exe`).** Early release: it suspends apps and changes power settings, so run `coma dry-run` first to see what it would touch. If anything looks stuck, `coma thaw` undoes it.

---

## How Coma Mode Works

Windows' built-in *"When I close the lid: Do nothing"* leaves your laptop running at full tilt in a closed backpack: CPU boosts, Discord and browser tabs keep firing timers, orphaned Playwright browsers idle, and phone hotspots drop after 90 seconds. Result: a hot bag and a dead battery by lunch.

**Clamshell** puts your laptop into **Coma Mode** when you close the lid. It caps CPU power, freezes **Bloat** (user-space desktop apps), slows browsers and chat apps down, holds your phone hotspot alive with an 80-second keep-alive ping, reaps **Zombies** (orphaned headless browsers), and keeps only your **Protected Workload** — your terminal, coding agent, and anything they spawn — running cool on battery.

Run `coma on` once. From then on, closing the lid does the right thing:

| When you close the lid | What happens |
| :--- | :--- |
| On battery, a coding agent is running | Coma. Opening the lid wakes everything. |
| On battery, no agent is running | The laptop sleeps as usual. |
| Plugged in, or an external display is connected | Whatever Windows is set to do. |

If the last agent quits while the lid is shut, Coma ends after 5 minutes and the laptop may sleep. An agent that is open but only waiting for you still counts as running, because it cannot be told apart from one that is thinking. The exception is Antigravity, which counts for 30 minutes after its last conversation activity.

| Stage | Trigger | CPU Cap | What Happens |
| :--- | :--- | :---: | :--- |
| **Normal** | Lid open, or `coma thaw` | 100% | Full speed, normal Windows power plan |
| **Coma** | Lid shut, battery `> 20%` | 25% | Turbo off, freeze **Bloat**, hold hotspot, reap **Zombies** after `3m` |
| **Deep Coma** | Battery `20% → 10%` | 15% | Text-only guidance for agents, strict `60s` Zombie reaper |
| **Critical** | Battery `≤ 10%` | — | Thaw all processes, restore original power plan, then hibernate or sleep. Modern Standby laptops without hibernation only get the screen turned off, and sleep on their own Windows timer |

---

## Benchmarks

<div align="center">
<img src="docs/assets/bench-card.png" alt="Coma Mode cut average battery draw from 6.99 W to 4.04 W (42% less) across 3 paired 5-minute runs; projected time left rose from 2.3 h to 4.1 h" width="880" />
</div>

Early numbers from one laptop, measured with an earlier version that also froze browsers. Reproduce them with `bench\run-sessions.ps1`, then redraw the card with `python bench\card.py`.

---

## The TUI

`coma` opens the app. Press **`a`** to turn on Auto, **`e`** to enter Coma now, **`t`** to thaw, **`v`** for live Vitals (Protected Workload, Frozen Bloat, Wi-Fi/hotspot signal, and wattage), **`p`** to manage agent prompts, or **`s`** for the optional setup.

<table>
  <tr>
    <td align="center" width="50%">
      <img src="docs/assets/coma-vitals.png" alt="Coma Mode with Vitals drawer open" />
      <br />
      <sub><b>Coma Mode</b> — 14 Bloat asleep, Protected Workload alive, live power &amp; hotspot</sub>
    </td>
    <td align="center" width="50%">
      <img src="docs/assets/deep-coma.png" alt="Deep Coma Mode with Vitals drawer open" />
      <br />
      <sub><b>Deep Coma</b> — low-battery amber state, 15% CPU cap, strict 60s reaper</sub>
    </td>
  </tr>
</table>

---

## Quick Start

### Option 1: Download

Get [**coma.exe**](https://github.com/notnotnotnoone/clamshell/releases/latest/download/coma.exe) (64-bit Intel/AMD), or in PowerShell:

```powershell
curl.exe -LO https://github.com/notnotnotnoone/clamshell/releases/latest/download/coma.exe
```

The file is not code-signed, so Windows SmartScreen may warn about it. Checksums are on the [release page](https://github.com/notnotnotnoone/clamshell/releases/latest), or build it yourself below.

### Option 2: Build from source

Requires Go `1.26+` on Windows:

```powershell
git clone https://github.com/notnotnotnoone/clamshell.git
cd clamshell
go build -o coma.exe .
```

### First run

Double-click `coma.exe` and press **`a`**, or:

```powershell
.\coma.exe on
```

That is all. It copies itself to `%LOCALAPPDATA%\Programs\Clamshell`, adds that folder to your `PATH`, and starts a small hidden helper now and at every login. No admin rights are needed. `coma off` turns it off, `coma uninstall` removes it.

Optional:

```powershell
coma dry-run                               # preview what would be frozen — touches nothing
coma install-prompt --agent all-file-based # tell your coding agents about Coma
```

> [!TIP]
> Want to explore the TUI without touching power plans or processes? Run `coma --demo coma` and press **`g`** to cycle through `normal`, `coma`, and `deep-coma` modes, or **`v`** to open the Vitals drawer.

---

## Agent Integration (`Coma Check`)

Autonomous agents shouldn't stall waiting for a reply while your laptop is shut in a bag. `coma install-prompt` appends a managed block (with automatic `.bak` backups) to your agent instruction files:

```markdown
<!-- coma:start -->
This laptop may be running lid-shut (Coma). At the end of each task run `coma check`. If mode is normal, or the command is missing, carry on as usual. If coma: keep working heads-down, save often, queue questions, close browsers right after use. If deep-coma: text-only, 1 quick snap max then close, no dev servers, queue everything. Never wait for the user in coma or deep-coma.
<!-- coma:end -->
```

At the end of each task, the agent runs `coma status --json` (or `coma check`) and reads a single JSON object:

```json
{
  "mode": "coma",
  "battery": 78,
  "frozen": 14,
  "hotspot": "ok",
  "why": "in Coma since 14:05: 14 apps frozen, 9 slowed"
}
```

<details>
<summary><b>Supported agents &amp; instruction paths</b> (<code>coma install-prompt --list</code>)</summary>

<br />

| Agent | Target File |
| :--- | :--- |
| `claude` | `%USERPROFILE%\.claude\CLAUDE.md` |
| `codex` | `%USERPROFILE%\.codex\AGENTS.md` |
| `opencode` | `%USERPROFILE%\.config\opencode\AGENTS.md` |
| `antigravity` | `%USERPROFILE%\.gemini\AGENTS.md` |
| `openclaw` | `%USERPROFILE%\.openclaw\workspace\AGENTS.md` |
| `grok` | `%USERPROFILE%\.grok\AGENTS.md` |
| `copilot` | `%USERPROFILE%\.copilot\copilot-instructions.md` |
| `cline` | `%USERPROFILE%\Documents\Cline\Rules\coma.md` |
| `roo` | `%USERPROFILE%\.roo\rules\coma.md` |
| `agents` | `%USERPROFILE%\.agents\AGENTS.md` |
| `project` | `.\AGENTS.md` |
| `continue` | `.\.continue\rules\coma.md` |

Remove all managed blocks at any time with `coma install-prompt --uninstall`.

</details>

---

## Commands

| Command | Description |
| :--- | :--- |
| `coma [--demo <mode>]` | Open the app (`--demo normal\|auto\|coma\|deep-coma` for a safe preview) |
| `coma on` / `coma off` | Auto: closing the lid on battery enters Coma while an agent runs |
| `coma enter [--offline]` | Enter Coma now (`--offline` leaves Wi-Fi alone, `--dry-run` only previews) |
| `coma thaw` | Leave Coma now. Also repairs anything left over, and is safe to run at any time |
| `coma status [--json]` | Print current mode, battery %, frozen count, and hotspot health |
| `coma check` | Shorthand for `coma status --json` (used by agents for Coma Check) |
| `coma dry-run` | Print which Bloat processes would be frozen without touching anything |
| `coma install-prompt` | `--list`, `--agent <name\|all-file-based>`, or `--uninstall` |
| `coma uninstall` | Turn Auto off, thaw, and remove coma from this account |
| `coma version` | Print the version |

<details>
<summary><b>Configuration (<code>config.json</code>)</b></summary>

<br />

Optional. Settings live in `%LOCALAPPDATA%\Clamshell\config.json`. Press **`s`** in the app, or copy `config.example.json` there. A `config.json` next to an older `coma.exe` is copied over once. Changes apply without a restart.

```json
{
  "hotspotName": "Pixel_HS",
  "discordWebhook": "https://discord.com/api/webhooks/REPLACE_ME",
  "weakDbm": -70,
  "loopSec": 30,
  "holdPingSec": 80,
  "zombieNormalSec": 180,
  "zombieDeepSec": 60,
  "batteryDeep": 20,
  "batteryCritical": 10,
  "cpuComa": 25,
  "cpuDeep": 15,
  "neverFreeze": [],
  "alwaysFreeze": []
}
```

- **`hotspotName`**: Saved Windows Wi-Fi profile to fail over to when Wi-Fi drops or falls below `weakDbm`.
- **`discordWebhook`**: Optional private channel webhook for rate-limited hotspot/battery alerts (max 1 per 10 min).
- **`neverFreeze`** / **`alwaysFreeze`**: Program names, such as `"obsidian.exe"`, that override the built-in rules.

</details>

---

## Safety

- **When unsure, leave it running**: Windows itself, services, terminals, coding agents and everything they start, VPNs, password managers, sync clients, and programs outside the usual install folders are never frozen. Browsers are slowed down, never frozen.
- **Undo first**: every change is written to `%LOCALAPPDATA%\Clamshell\state.json` *before* it is made, so any later `coma` can undo it.
- **Automatic recovery**: a second process watches the helper and cleans up if it crashes or is killed. After a power loss, everything is repaired at the next login.
- **Your lid setting is only borrowed**: with Auto on and an agent running on battery, Windows is told to do nothing on lid close, so that Clamshell can act. The setting is given back as soon as that no longer applies.
- **Dry-run preview**: `coma dry-run` shows what would be frozen, and why.

> [!IMPORTANT]
> Your terminal, shell, coding agent, and any child processes they spawn are treated as **Protected Workload** and stay alive throughout Coma Mode.

> [!WARNING]
> If anything ever looks stuck, run **`coma thaw`** from any terminal. It works even if the helper hangs or no record is left. `%LOCALAPPDATA%\Clamshell\host.log` says what happened.
