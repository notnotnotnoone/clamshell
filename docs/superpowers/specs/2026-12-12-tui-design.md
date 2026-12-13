# Clamshell — Phase 2 TUI Design Spec (`coma tui`)

**Date:** 2026-12-12
**Status:** Approved for planning
**Scope:** Phase 2 terminal UI (`coma tui`) in Go using Bubble Tea, Lip Gloss, and Bubbles, compiled into the existing single `coma.exe` binary.

---

## 1. Purpose & Design Philosophy

`coma tui` is the activator, live wake screen, and first-run onboarding interface for Clamshell.

**Core aesthetic:** Ultra-minimalist centered TUI (inspired by OAuth/CLI device-code onboarding screens) paired with atmospheric ASCII art, mode-mapped editorial color palettes, and a smooth animated **Split Reveal** vitals drawer.

**Non-negotiable visual rules:**
- **Zero chunky default chrome:** No Textual-style full-width bottom keybinding bars, no top tab strips, no noisy borders.
- **Whisper-quiet navigation:** A single muted-gray hint line floats beneath the centered card (`v vitals · p prompts · s setup · q`).
- **Glossary fidelity:** Use [CONTEXT.md](../../../CONTEXT.md) terms verbatim everywhere in UI copy: `Coma Mode`, `Deep Coma`, `Coma Check`, `Protected Workload`, `Bloat`, `Zombie`.
- **Frozen backend contract:** `coma status --json` and `coma check` remain 100% unchanged.

---

## 2. Visual System & Mode-Mapped Palettes

The TUI automatically shifts its palette and full-viewport low-contrast ASCII backdrop texture based on the current mode. All four palettes share the same muted, editorial tonal discipline so transitions feel cohesive while giving instant 0.1-second state recognition on lid-open.

| Mode | Palette | Surface / Ground | Muted / Chrome | Mid Accent | Foreground / Highlight | Backdrop Texture |
| --- | --- | --- | --- | --- | --- | --- |
| **Standby (`normal`)** | **Moon haze** | `#23262E` | `#343A40` / `#747B8B` | `#A19D99` | `#E2D8C7` | Subtle film-grain dots (`. ·`) |
| **Coma (`coma`)** | **Snow country** | `#252A32` | `#59606B` | `#9BA2AC` | `#C7CBD4` / `#E8EAEE` | Vertical ASCII ramp (`. : - = + * # % @`) |
| **Deep Coma (`deep-coma`)** | **Autumn ridge** | `#24180F` | `#592E1C` | `#A45631` / `#C88050` | `#EACB9D` | Diamond-dot matrix (`· ◇`) |
| **Critical (`critical`)** | **Shrine gate** | `#10121E` | `#2D1B27` | `#7C2932` / `#C57871` | `#E2C9CE` | Subtle horizontal scanline bands |

The backdrop is rendered at low contrast behind the solid dark-surface floating card so foreground typography stays razor-sharp.

---

## 3. Layout, ASCII Art & Motion

### 3.1 Ultra-Minimal Default View (Drawer Closed)
Dead center in the terminal sits a compact, muted-gray framed card (~32–36 cols wide) containing only:
1. **Animated ASCII Clamshell:** Open in `normal`, shut with slow ambient `zZz` in `coma`/`deep-coma`/`critical`. Plays a 4-frame lid-shut or lid-open transition (~320ms) on `enter` and `thaw`.
2. **ASCII Wordmark:** `CLAMSHELL` (Standby), `COMA` (Coma Mode), `DEEP COMA` (Deep Coma), `CRITICAL` (Critical).
3. **Battery Readout:** Percentage + thin muted-gray progress bar (e.g., `78%  ▓▓▓▓▓▓▓▓░░`).
4. **Primary Action Pill:** `[ e · enter coma ]` in Standby (plus `[o]` offline hint and `HOTSPOT NOT FOUND` pre-bag warning badge when hotspot is missing), or `[ t · thaw ]` when in Coma/Deep Coma/Critical.
5. **Whisper Footer (outside card):** `v vitals · p prompts · s setup · q` (in Standby, also `d dry-run`).

### 3.2 Animated `[v]` Split Reveal Drawer (Drawer Open)
Pressing `[v]` smoothly animates (`cubicOut`, ~220ms at 30fps) from closed (`0.0`) to open (`1.0`):
- **Wide terminals (`width >= 96`):** The minimal hero card glides smoothly to the left while the **Vitals Drawer** slides out on the right, side-by-side.
- **Narrow terminals (`width < 96`):** Automatically falls back to unfolding the Vitals Drawer smoothly downward beneath the hero card.
- **Very small terminals (`width < 60` or `height < 18`):** Skips the backdrop and compacts padding cleanly without crashing or wrapping brokenly.

**Vitals Drawer Contents (scrollable via `↑/↓` or `j/k`):**
- **Live Insight / Cool Fact header:** One concise dynamic fact (e.g. `14 Bloat asleep · hold-ping in 42s`, or `Dry-run preview · 0 processes touched`).
- **Protected Workload (Alive):** Everything *not* frozen — terminal, coding agent, active child processes.
- **Frozen Bloat & Zombies:** Suspended processes grouped by name with counts (e.g. `chrome.exe (×8)`), EcoQoS-throttled processes (`~`), and count of reaped Zombies (`☠`).
- **Network & Hotspot:** Connected SSID, signal bars + dBm, last ping latency, hold-ping countdown, Discord alert state (`armed`, `cooldown`, or `not configured`).
- **Power & Session:** Active power plan name, CPU cap (`25%` / `15%`), time elapsed in Coma Mode.

### 3.3 Zero Idle CPU Rule
- Fast 30fps `tea.Tick` runs **only** while the drawer slide (~220ms) or clamshell lid transition (~320ms) is in progress, and stops completely once settled.
- Ambient `zZz` breath ticks at a slow 1.5s cadence only while in Coma/Deep Coma.
- Status polling runs every 5s; full process/network inspection (`InspectVitals`) runs only when the `[v]` drawer is open (or on demand for `[d]` dry-run).

---

## 4. Screens & Interactive Flows

`coma tui` routes automatically to the right screen on launch:
1. **First-Run Setup Wizard** — launches automatically when `config.json` is missing or `hotspotName` is empty; also reachable anytime via `[s]`.
2. **Standby / Activator** — launches when configured and current mode is `normal`.
3. **Active Coma / Wake Screen** — launches when current mode is `coma`, `deep-coma`, or `critical`.

### 4.1 First-Run Setup Wizard (`1/3 · 2/3 · 3/3`)
Centered minimal card, one focused task per step:
- **Step 1 — Hotspot:** Centered `textinput` for `hotspotName`. Lists detected Windows saved Wi-Fi profiles quietly below so the user can pick with `↑/↓` + `Tab`/`Enter` or type manually.
- **Step 2 — Discord Webhook (optional):** Centered `textinput` for `discordWebhook` (masked on display as `https://discord.com/api/webhooks/••••`, never logged) + `[ b · send test buzz ]` action that fires a real test POST via `core/notify` and shows inline `✓ buzz sent` or the error string.
- **Step 3 — Agent Prompts:** Embeds the Prompts Checklist (below). Completing Step 3 saves `config.json` and transitions to Standby.

### 4.2 Prompts Checklist (`[p]` anytime, or Setup Step 3)
Centered card listing all agents returned by `core/prompt` (`Claude`, `Codex`, `OpenCode`, `Project AGENTS.md`, `Antigravity`, `OpenClaw`, `Grok`, `Copilot`, `Cline`, `Roo`, `Aider`, `Continue`) with status markers:
- `● installed` · `○ available` · `✕ error`
- Keys: `↑/↓` (or `j/k`) move, `Enter` / `Space` install or reinstall selected, `[a]` install all file-based, `[u]` uninstall selected, `[c]` copy snippet to Windows clipboard (or **Copy fix prompt** when an agent returns `{ ok: false, fixPrompt }`), `Esc` return.

### 4.3 Dry-Run Preview (`[d]` from Standby)
Opens the animated `[v]` drawer in **Dry-Run** mode: displays would-freeze Bloat vs Protected Workload using `core/freeze` eligibility rules with zero OS mutations.

### 4.4 Safe Demo / Preview Flag
`coma tui --demo <normal|coma|deep-coma|critical>` runs the full TUI against realistic mock data with zero OS mutations — allowing safe visual verification in Windows Terminal and clean demo GIF recording across all modes.

---

## 5. Package Architecture & Boundaries

Add Charm's TUI dependencies to `go.mod`:
- `github.com/charmbracelet/bubbletea`
- `github.com/charmbracelet/lipgloss`
- `github.com/charmbracelet/bubbles`

Create focused, independently testable files under `tui/`:

- `tui/theme.go` — Mode-to-palette mapping (`Moon haze`, `Snow country`, `Autumn ridge`, `Shrine gate`) and Lip Gloss style constructors.
- `tui/art.go` — ASCII clamshell animation frames, mode wordmarks, `zZz` frames, and full-viewport low-contrast ASCII-dithered backdrop renderer.
- `tui/anim.go` — Pure-math `cubicOut` easing and animation state machines for drawer reveal and clamshell lid transitions (guarantees tick termination when settled).
- `tui/data.go` — `Backend` interface and view-model structs (`StatusSnapshot`, `VitalsSnapshot`, `ProcessGroup`, `NetSnapshot`, `PromptItem`, `SetupConfig`). Production adapter wires directly to Phase 1 `core/*` packages (`core/batt`, `core/state`, `core/proc`, `core/freeze`, `core/netx`, `core/notify`, `core/prompt`, `core/power`) and `main.go`'s enter/thaw/config helpers. Demo adapter powers `--demo`.
- `tui/drawer.go` — Vitals & Dry-Run drawer renderer with `bubbles/viewport` scrolling and responsive Split Reveal (`>= 96` cols) vs downward unfold (`< 96` cols).
- `tui/wizard.go` — 3-step First-Run Setup Wizard using `bubbles/textinput`.
- `tui/prompts.go` — Interactive Prompts Checklist with clipboard copy / Copy fix prompt fallback.
- `tui/model.go` — Top-level Bubble Tea `Model` (`Init`, `Update`, `View`), keyboard routing, and `Run(backend Backend, opts Options) error`.
- `main.go` — Replace the Phase 1 `cmdTUI` stub with `tui.Run(...)` supporting `--demo <mode>`.

---

## 6. Error Handling & Safety

- **Alt-screen & terminal restore:** Bubble Tea runs with `tea.WithAltScreen()`; `q` and `Ctrl+C` always exit cleanly and restore terminal state.
- **No accidental live mutation during dev/demo:** `--demo` uses an in-memory `demoBackend` that never calls `powercfg`, `NtSuspendProcess`, `netsh`, or Discord webhooks.
- **Graceful degraded data:** If Wi-Fi interface query or battery read fails, the UI shows `—` / `unknown` and a subtle inline error line instead of crashing.
- **Clipboard fallback:** Windows clipboard copy uses `clip.exe` (built into Windows); if unavailable, shows the fix prompt inline inside the card so the user can still copy it.
- **Secret hygiene:** `discordWebhook` is masked in UI display and never written to debug logs or stdout.

---

## 7. Testing Strategy

All automated tests run in `tui/*_test.go` against a deterministic `fakeBackend` with zero Windows API side effects:
1. **Theme mapping (`theme_test.go`):** Verifies each mode (`normal`, `coma`, `deep-coma`, `critical`) maps to its exact palette and backdrop pattern.
2. **Animation math (`anim_test.go`):** Verifies `cubicOut` bounds `[0, 1]`, transition completion, and that ticks stop once settled (enforcing ~0% idle CPU).
3. **Layout & responsiveness (`drawer_test.go`, `model_test.go`):** Verifies minimal closed view contains `COMA` + `%` + quiet footer without drawer content; verifies `[v]` opens Split Reveal at `120×35`, vertical unfold at `80×30`, and renders safely at `50×16`.
4. **Interactive flows (`wizard_test.go`, `prompts_test.go`, `model_test.go`):**
   - Missing config auto-routes to Setup Wizard → completing steps saves config and routes to Standby.
   - Test buzz invokes `TestDiscordBuzz` and surfaces success/error inline.
   - Prompts checklist installs, uninstalls, and surfaces `[c] Copy fix prompt` on failure.
   - `[d]` opens Dry-Run drawer without calling `Enter`.
   - `[t]` invokes `Thaw()` and triggers lid-open transition.
5. **Human visual smoke:** Run `coma tui --demo coma`, `--demo deep-coma`, `--demo critical`, and `--demo normal` in Windows Terminal to verify colors, ASCII art, and Split Reveal feel before live testing.
