# Clamshell — PRD

## Problem

Windows laptops die in a bag running coding agents. Vanilla lid-close (Do Nothing) keeps everything alive at full power: CPU boosts, Discord/Chrome timers fire, orphaned Playwright browsers idle, phone hotspot drops after 90s. Result: dead by lunch + hot bag.

## Product

Single Go binary `coma` that puts a lid-shut Windows laptop into Coma Mode: only the agentic session stays alive, everything else sleeps. Open lid → fire `COMA MODE` TUI + one-key thaw.

Portfolio-padding, not flagship. Backend super good first, TUI after backend 100% done.

## Users

- You, biking/school, backpack 24/7 agent runs, parental-locked phone (no new apps, Discord already installed).

## Stages (battery)

- `Normal` lid open, full speed.
- `Coma` lid shut + battery >20%: CPU 25%, no turbo, screen off 1min, sleep Never, lid Do Nothing. Freeze Bloat, hold hotspot, reap zombie browsers after 3min.
- `Deep Coma` 20%→10%: CPU 15%, text-only + 1 quick snap max (close in 60s or reaped + throttled), queue questions, hotspot hold at low rate + offline escape hatch.
- `Critical` ≤10%: thaw all, restore power plan, hibernate to zero.

## Commands (v1)

`coma enter | coma exit | coma status [--json] | coma thaw | coma dry-run | coma tui`
`coma install-prompt --list | --agent <name> | --agent all-file-based | --uninstall`

`status --json` frozen contract:
`{ "mode": "normal|coma|deep-coma|critical", "battery": 42, "frozen": 12, "hotspot": "ok|weak|missing", "why": "wifi weak, discord pinged" }`
Agent runs this as Coma Check at end of each task. Never blocks waiting in coma.

## Hotspot

User turns HS on once, we hold it. Single 30s loop does ping (1.1.1.1) + signal read. Keep-alive ping every 80s (just under 90s phone timeout). Jump to saved HS when no-net twice in a row OR signal under relatively-weak (~-70dBm, 2 bars). Never on healthy WiFi.

Phone notify: Discord webhook (zero new installs). Private `#coma` channel, muted, webhook saved in local `config.json`. Send max 1 per 10min, semi-alive only, auto-delete on connect optional. Pre-bag gate: `coma enter` warns `HOTSPOT NOT FOUND` while lid open. In-bag: quiet retry (+ optional beep). Calendar/Tasker = v2/never. True seamless = never.

## Safety (non-negotiable)

1. Never-touch: `C:\Windows/*`, SYSTEM-owned, own ancestor chain (terminal/shell/agent) in normal coma. Hard-coded.
2. `--dry-run` prints would-freeze PIDs, touches nothing. Live freeze test only on self-spawned `notepad.exe`, never real Chrome/Discord.
3. State file before any freeze: `{ originalPlan, comaPlan, frozenPIDs[] }`. `Ctrl+C`/crash/lid-open auto-thaws. `coma thaw` emergency unfreeze. `config.json` in repo gitignored + `config.example.json` committed. Secrets never committed.

## Install-prompt (autonomous agent)

README ships 2-line snippet. `install-prompt` appends with `<!-- coma:start -->` managed block + `.bak` backup, idempotent. TUI setup asks once. File-based auto, UI-only dropped.

Supported (Cursor/Windsurf out, Gemini CLI deprecated → Antigravity in):
Claude `%USERPROFILE%\.claude\CLAUDE.md`, Codex `%USERPROFILE%\.codex\AGENTS.md`, OpenCode `%USERPROFILE%\.config\opencode\AGENTS.md`, T3/OpenCode via `./AGENTS.md`, Antigravity `%USERPROFILE%\.gemini\AGENTS.md`, OpenClaw `%USERPROFILE%\.openclaw\workspace\AGENTS.md`, Grok `%USERPROFILE%\.grok\AGENTS.md`, Copilot `%USERPROFILE%\.copilot\copilot-instructions.md`, Cline `Documents\Cline\Rules\` + `~/.agents/AGENTS.md`, Roo `~/.roo/rules/`, Aider/Continue project-only + copy fallback.

Fail → returns `{ ok, error, fixPrompt }`, TUI shows `[Copy fix prompt]`. Auto-spawn agent to fix = v2.

## TUI (Phase 2, after backend done)

`coma tui` = activator + wake screen. Big `COMA MODE`, live battery/frozen counts, `[t]haw [q]uit`, first-run setup wizard (hotspot name, Discord webhook + Send test buzz, install-prompt checklist). Fire styling, keyboard-first, same Go binary (Bubble Tea). No lock-screen takeover (v1 terminal TUI only).

## Non-goals v1

True seamless handoff, Bluetooth tethering, Tasker/Shortcuts automation, Virtual Display Driver, lock-screen takeover, auto-spawn fixer, full test suite/watch runners in coma.

## Success

Lid shut 8h: agent alive, bag cool (~4-6W vs 15-25W), HS held, 10% hibernate clean, open lid → thaw <1s, demo GIF possible.
