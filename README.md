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
> **Windows-only, single Go binary (`coma.exe`).** Clamshell is in early development — prebuilt `.exe` binaries will be published on GitHub Releases starting with `v0.1`, or you can build from source in seconds with Go.

---

## How Coma Mode Works

Windows' built-in *"When I close the lid: Do nothing"* leaves your laptop running at full tilt in a closed backpack: CPU boosts, Discord and browser tabs keep firing timers, orphaned Playwright browsers idle, and phone hotspots drop after 90 seconds. Result: a hot bag and a dead battery by lunch.

**Clamshell** puts your laptop into **Coma Mode** when you close the lid. It caps CPU power, freezes **Bloat** (user-space desktop apps), holds your phone hotspot alive with an 80-second keep-alive ping, reaps idle **Zombies** (orphaned headless browsers/dev servers), and keeps only your **Protected Workload** — your terminal, coding agent, and anything they spawn — running cool on battery.

| Stage | Trigger | CPU Cap | What Happens |
| :--- | :--- | :---: | :--- |
| **Normal** | Lid open | 100% | Full speed, normal Windows power plan |
| **Coma** | Lid shut, battery `> 20%` | 25% | Turbo off, freeze **Bloat**, hold hotspot, reap **Zombies** after `3m` |
| **Deep Coma** | Battery `20% → 10%` | 15% | Text-only guidance for agents, strict `60s` Zombie reaper |
| **Critical** | Battery `≤ 10%` | — | Thaw all processes, restore original power plan, hibernate (falls back to sleep if hibernation is off) |

---

## Benchmarks

<div align="center">
<img src="docs/assets/bench-card.png" alt="Coma Mode cut average battery draw from 6.99 W to 4.04 W (42% less) across 3 paired 5-minute runs; projected time left rose from 2.3 h to 4.1 h" width="880" />
</div>

Early numbers from one laptop. Reproduce them with `bench\run-sessions.ps1`, then redraw the card with `python bench\card.py`.

---

## The TUI

`coma tui` is both your activator and wake-up dashboard — press **`v`** for live Vitals (Protected Workload, Frozen Bloat, Wi-Fi/hotspot signal, and wattage), **`p`** to manage agent prompts, **`s`** for setup, or **`t`** to thaw in under a second.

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

### Option 1: Download a release (recommended once published)

Grab `coma.exe` from the [GitHub Releases](https://github.com/notnotnotnoone/clamshell/releases) page and place it anywhere on your `PATH`.

### Option 2: Build from source

Requires Go `1.26+` on Windows:

```powershell
git clone https://github.com/notnotnotnoone/clamshell.git
cd clamshell
go build -o coma.exe .
```

### First run

```powershell
coma tui                                  # interactive setup (hotspot, Discord webhook, agent prompts)
coma dry-run                              # preview which Bloat PIDs would be frozen — touches nothing
coma install-prompt --agent all-file-based # wire Coma Check into your coding agents
```

> [!TIP]
> Want to explore the TUI without touching power plans or processes? Run `coma tui --demo coma` and press **`g`** to cycle through `normal`, `coma`, and `deep-coma` modes, or **`v`** to open the Vitals drawer.

---

## Agent Integration (`Coma Check`)

Autonomous agents shouldn't stall waiting for a reply while your laptop is shut in a bag. `coma install-prompt` appends a managed block (with automatic `.bak` backups) to your agent instruction files:

```markdown
<!-- coma:start -->
Running lid-shut in Coma. Check coma status at end of each task. If coma: keep working heads-down, save often, queue questions, close browsers right after use. If deep-coma: text-only, 1 quick snap max then close, no dev servers, queue everything. Never wait for user in coma.
<!-- coma:end -->
```

At the end of each task, the agent runs `coma status --json` (or `coma check`) and reads a single JSON object:

```json
{
  "mode": "coma",
  "battery": 78,
  "frozen": 14,
  "hotspot": "ok",
  "why": "on saved hotspot"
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
| `coma tui [--demo <mode>]` | Launch the interactive TUI (`--demo normal\|coma\|deep-coma` for safe preview) |
| `coma enter [--live] [--offline]` | Enter Coma Mode (`--live` applies real freeze/power changes; `--offline` skips hotspot checks) |
| `coma exit` / `coma thaw` | Unfreeze all suspended processes and restore your original Windows power plan |
| `coma status [--json]` | Print current mode, battery %, frozen count, and hotspot health |
| `coma check` | Shorthand for `coma status --json` (used by agents for Coma Check) |
| `coma dry-run` | Print which Bloat processes would be frozen without touching anything |
| `coma install-prompt` | `--list`, `--agent <name\|all-file-based>`, or `--uninstall` |

<details>
<summary><b>Configuration (<code>config.json</code>)</b></summary>

<br />

Copy `config.example.json` to `config.json` (gitignored so your webhook secret never gets committed), or let the `coma tui` setup wizard create it for you:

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
  "cpuDeep": 15
}
```

- **`hotspotName`**: Saved Windows Wi-Fi profile to fail over to when Wi-Fi drops or falls below `weakDbm`.
- **`discordWebhook`**: Optional private channel webhook for rate-limited hotspot/battery alerts (max 1 per 10 min).

</details>

---

## Safety

- **Hard-coded never-touch list**: `C:\Windows\*`, `SYSTEM`-owned processes, and your entire ancestor chain (terminal, shell, coding agent, and their children) are never frozen.
- **State persisted first**: `.coma-state.json` records your original power plan and frozen PIDs *before* suspending a single process.
- **Automatic recovery**: Opening the lid, pressing `Ctrl+C`, or an unexpected exit automatically thaws everything and restores your power plan.
- **Dry-run preview**: `coma dry-run` lets you inspect eligibility before ever running `--live`.

> [!IMPORTANT]
> Your terminal, shell, coding agent, and any child processes they spawn are treated as **Protected Workload** and stay alive throughout Coma Mode.

> [!WARNING]
> If anything ever gets stuck suspended after a hard power loss, run **`coma thaw`** from any terminal to immediately resume every PID recorded in `.coma-state.json` and restore your original power plan.
