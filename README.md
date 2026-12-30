<div align="center">

# Clamshell

### Close your laptop. Your coding agent keeps working.

Clamshell puts everything else on your Windows laptop to sleep, so Claude Code, Codex and friends<br />can finish the job on battery, with the lid shut.

[![Latest release](https://img.shields.io/github/v/release/notnotnotnoone/clamshell?style=flat-square&color=E8AE7E)](https://github.com/notnotnotnoone/clamshell/releases/latest)
[![Windows 10 and 11](https://img.shields.io/badge/Windows-10%20%7C%2011-0078D6?style=flat-square)](#install)
[![MIT license](https://img.shields.io/badge/license-MIT-111827?style=flat-square)](LICENSE)

[**Download coma.exe**](https://github.com/notnotnotnoone/clamshell/releases/latest/download/coma.exe) · [How it works](#how-it-works) · [Is it safe?](#will-it-break-my-laptop) · [Commands](#commands)

<br />

<img src="docs/assets/clamshell-hero.png" alt="The Clamshell app, ready to turn on Auto" width="880" />

</div>

## Why

Your agent is halfway through a long task and you have to leave. Windows gives you two choices:

- **Let it sleep**, and the agent stops the moment the lid closes.
- **Set the lid to "do nothing"**, and the whole laptop keeps running in your bag: browser tabs, Discord, CPU boost and all. You get a hot bag and a flat battery.

Clamshell is the third choice. When the lid closes, it caps the CPU, freezes the desktop apps you left open, slows down browsers and chat apps, and leaves your terminal and agent alone. Open the lid and everything wakes up where you left it.

<div align="center">
<img src="docs/assets/bench-card.png" alt="Coma Mode cut average battery draw from 6.99 W to 4.04 W (42% less) across 3 paired 5-minute runs; projected time left rose from 2.3 h to 4.1 h" width="880" />
</div>

<sub>Early numbers from one laptop, measured with an earlier version that also froze browsers. Run it on yours with <code>bench\run-sessions.ps1</code>.</sub>

## Install

In PowerShell:

```powershell
curl.exe -LO https://github.com/notnotnotnoone/clamshell/releases/latest/download/coma.exe
.\coma.exe dry-run   # shows what it would freeze, changes nothing
.\coma.exe on        # that's it, now just close the lid
```

One file, no admin rights, no account. `coma on` copies it to `%LOCALAPPDATA%\Programs\Clamshell`, adds that folder to your `PATH`, and starts a small hidden helper now and at every login. `coma off` turns it off and `coma uninstall` removes it.

> [!NOTE]
> This is an early release. `coma.exe` is not code-signed, so Windows SmartScreen may warn about it. Checksums are on the [release page](https://github.com/notnotnotnoone/clamshell/releases/latest), and it needs a 64-bit Intel or AMD machine.

<details>
<summary><b>Build it from source</b></summary>

<br />

Requires Go `1.26+` on Windows:

```powershell
git clone https://github.com/notnotnotnoone/clamshell.git
cd clamshell
go build -o coma.exe .
```

</details>

**Just curious?** `coma --demo coma` opens the app with made-up data and touches nothing. Press **`g`** to cycle through the modes and **`v`** for Vitals.

## How it works

After `coma on`, closing the lid does the right thing by itself:

| When you close the lid | What happens |
| :--- | :--- |
| On battery, a coding agent is running | **Coma Mode.** The agent keeps working, everything else quiets down. |
| On battery, no agent is running | The laptop sleeps as usual. |
| Plugged in, or an external display is connected | Whatever Windows is set to do. |

In Coma Mode, Clamshell also:

- **keeps your phone hotspot alive** by pinging it every 80 seconds, because many phones turn it off when it goes quiet
- **ends abandoned headless browsers** that agents leave behind
- **saves more as the battery drops**, then wakes your apps and hibernates or sleeps at 10% where the laptop allows it

<details>
<summary><b>What happens at each battery level</b></summary>

<br />

| Stage | Trigger | CPU Cap | What Happens |
| :--- | :--- | :---: | :--- |
| **Normal** | Lid open, or `coma thaw` | 100% | Full speed, normal Windows power plan |
| **Coma** | Lid shut, battery `> 20%` | 25% | Turbo off, freeze **Bloat**, hold hotspot, reap **Zombies** after `3m` |
| **Deep Coma** | Battery `20% → 10%` | 15% | Text-only guidance for agents, strict `60s` Zombie reaper |
| **Critical** | Battery `≤ 10%` | — | Thaw all processes, restore original power plan, then hibernate or sleep. Modern Standby laptops without hibernation only get the screen turned off, and sleep on their own Windows timer |

**Bloat** is the desktop apps you left open. **Zombies** are idle headless browsers that an agent started and forgot.

</details>

<details>
<summary><b>What counts as a running agent</b></summary>

<br />

An agent that is open but only waiting for you still counts as running, because it cannot be told apart from one that is thinking. The exception is Antigravity, which counts for 30 minutes after its last conversation activity. Agents inside WSL are not detected.

Agents are recognised by their command-line programs, including Claude Code, Codex, OpenCode, Gemini CLI, Aider and Goose, and by apps such as Cursor, Windsurf and Antigravity. TokenShare is kept running in Coma, and a friend's TokenShare session or a borrowed chat through T3 Code counts as a running agent.

If the last agent quits while the lid is shut, Coma ends after 5 minutes and the laptop may sleep.

</details>

## Will it break my laptop?

It suspends apps and changes power settings, so it is built to be undone.

- **When unsure, leave it running**: Windows itself, services, terminals, coding agents and everything they start, VPNs, password managers, sync clients, and programs outside the usual install folders are never frozen. Browsers are slowed down, never frozen.
- **Undo first**: every change is written to `%LOCALAPPDATA%\Clamshell\state.json` *before* it is made, so any later `coma` can undo it.
- **Automatic recovery**: a second process watches the helper and cleans up if it crashes or is killed. After a power loss, everything is repaired at the next login.
- **Your lid setting is only borrowed**: with Auto on and an agent running on battery, Windows is told to do nothing on lid close, so that Clamshell can act. The setting is given back as soon as that no longer applies.
- **Dry-run preview**: `coma dry-run` shows what would be frozen, and why.

> [!IMPORTANT]
> Your terminal, shell, coding agent, and any child processes they spawn are treated as **Protected Workload** and stay alive throughout Coma Mode.

> [!WARNING]
> If anything ever looks stuck, run **`coma thaw`** from any terminal. It works even if the helper hangs or no record is left. `%LOCALAPPDATA%\Clamshell\host.log` says what happened.

## The app

`coma` opens the app. Press **`a`** to turn on Auto, **`e`** to enter Coma now, **`t`** to thaw, **`v`** for Vitals (what is running, what is frozen, Wi-Fi signal and wattage), **`p`** to manage agent prompts, or **`s`** for the optional setup.

<table>
  <tr>
    <td align="center" width="50%">
      <img src="docs/assets/coma-vitals.png" alt="Coma Mode with Vitals drawer open" />
      <br />
      <sub><b>Coma Mode</b>: 14 apps asleep, the agent still working</sub>
    </td>
    <td align="center" width="50%">
      <img src="docs/assets/deep-coma.png" alt="Deep Coma Mode with Vitals drawer open" />
      <br />
      <sub><b>Deep Coma</b>: below 20% battery, with a tighter CPU cap</sub>
    </td>
  </tr>
</table>

## Tell your agent about it

Optional, but useful: an agent that knows the lid is shut won't stop to ask you a question you can't see. `coma install-prompt --agent all-file-based` adds this to your agents' instruction files and keeps a `.bak` of each:

```markdown
<!-- coma:start -->
This laptop may be running lid-shut (Coma). At the end of each task run `coma check`. If mode is normal, or the command is missing, carry on as usual. If coma: keep working heads-down, save often, queue questions, close browsers right after use. If deep-coma: text-only, 1 quick snap max then close, no dev servers, queue everything. Never wait for the user in coma or deep-coma.
<!-- coma:end -->
```

`coma check` answers with:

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

## Contributing

Clamshell is young, and every laptop handles its lid a little differently. If something looks off, [open an issue](https://github.com/notnotnotnoone/clamshell/issues) with your laptop model and `%LOCALAPPDATA%\Clamshell\host.log`.

## License

[MIT](LICENSE)
