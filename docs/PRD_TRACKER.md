# [PRD] Clamshell Coma Mode backend v1

> Tracker publish failed: no issue tracker on this checkout (not a git repo).
> Labels wanted: `ready-for-agent`. Paste below into tracker when linked.

## Problem Statement

Windows laptops running coding agents die in a bag. Vanilla lid-close keeps the CPU boosting, Bloat timers firing, Zombie browsers idling, and the phone hotspot drops after ~90s of quiet. The user bikes with the laptop shut, needs the Protected Workload alive all day without cooking the bag, and uses a parental-locked phone with Discord already installed and no new apps allowed.

## Solution

A single Go binary that enters Coma Mode on lid-shut and thaws on lid-open. In Coma Mode only the Protected Workload stays alive: the terminal, the coding agent, anything they spawn, plus Windows core and networking. Bloat is frozen, Zombies are reaped, CPU is capped, hotspot is held with early failover and a Discord nudge. At low battery the system drops to Deep Coma (text-only, light browser snaps), then hibernates clean at the floor. A Coma Check at the end of each task lets the agent decide to keep working heads-down instead of waiting for a user who is away. A fire terminal TUI is Phase 2 after the backend is 100% done.

## User Stories

1. As a student biker, I want shut-lid to auto-enter Coma Mode, so that I don't have to type before bagging.
2. As a student biker, I want open-lid to auto-show COMA MODE with one-key thaw, so that I am usable in under a second.
3. As an agent runner, I want Bloat frozen on enter and thawed on exit, so that Discord and my old Chrome tabs stop burning battery.
4. As an agent runner, I want the Protected Workload to never freeze in Coma Mode, so that my terminal and agent survive.
5. As an agent runner, I want agent-spawned Chromium to keep running in Coma Mode, so that screenshots still work.
6. As an agent runner, I want orphaned headless browsers reaped after 3 min in coma, so that no Zombie kills the day.
7. As an agent runner, I want Deep Coma to allow one quick 60s snap then reap, so that light checks still pass at 15% battery.
8. As an agent runner, I want DOM snapshots preferred over PNG in Deep Coma, so that battery and tokens stay low.
9. As an agent runner, I want dev servers reaped when idle in Deep Coma, so that watchers don't leak.
10. As a backpack user, I want CPU capped at 25% in coma and 15% in deep, no turbo, so that the bag stays cool.
11. As a backpack user, I want screen off after 1 min and sleep Never in coma, so that the agent lives but the display sleeps.
12. As a backpack user, I want hibernate at 10% after thaw+restore, so that I never come back to zero.
13. As a user with a locked phone, I want to turn hotspot on once and have it held, so that no phone install is needed.
14. As a hotspot user, I want a single 30s loop doing ping plus signal read, so that battery isn't wasted on two timers.
15. As a hotspot user, I want failover when net fails twice or signal goes relatively weak (~-70dBm), so that dying WiFi jumps early.
16. As a hotspot user, I want hold pings every 80s, so that the 90s phone timeout never fires with minimal wakeups.
17. As a Discord user, I want one TURN ON HOTSPOT buzz max per 10 min only when WiFi is semi-alive, so that healthy WiFi stays silent and spam never happens.
18. As a Discord hater, I want a muted private channel with plain text and optional auto-delete on connect, so that it doesn't feel like a bot.
19. As a bag user, I want a pre-close HOTSPOT NOT FOUND gate while lid is open, so that I fix it before I can't see the screen.
20. As a bag user, I want quiet retry plus optional beep in-bag when hotspot is missing, so that it recovers without me.
21. As an offline worker, I want enter with offline mode with no hotspot hold, so that file-only work burns zero phone battery.
22. As an agent, I want to run a Coma Check at end of each task, so that I queue questions instead of waiting hours.
23. As an agent in coma, I want to keep working heads-down and save often, so that progress continues while the user bikes.
24. As an agent in deep-coma, I want text-only with queued work and no dev servers, so that I survive to 10%.
25. As a CLI user, I want enter, exit, status, thaw, dry-run, tui commands, so that TUI later is just a skin.
26. As a CLI user, I want status JSON frozen as mode/battery/frozen/hotspot/why, so that TUI and agents never break.
27. As a cautious user, I want dry-run to list would-freeze PIDs with zero mutation, so that demos are safe.
28. As a panicked user, I want thaw to always unfreeze and restore even with no daemon, so that Ctrl+C or crash never bricks me.
29. As a portfolio builder, I want config in repo gitignored with example committed, so that secrets never leak on GitHub.
30. As a portfolio builder, I want TUI first-run setup for hotspot, webhook test buzz, and prompt checklist, so that onboarding is one screen.
31. As a Claude Code user, I want one-click global prompt install with backup, so that autonomy works everywhere.
32. As a Codex user, I want global AGENTS.md install with backup, so that the same snippet applies.
33. As an OpenCode user, I want global plus project AGENTS.md install, so that both scopes are covered.
34. As a T3 Code user, I want project AGENTS.md install, so that it reads off the shared file.
35. As an Antigravity user, I want global AGENTS.md install, so that Gemini successor is covered.
36. As an OpenClaw user, I want workspace AGENTS.md install, so that the workspace picks it up.
37. As a Grok Build user, I want global AGENTS.md install, so that xAI CLI is covered.
38. As a Copilot CLI user, I want copilot-instructions install, so that Copilot respects coma.
39. As a Cline/Roo user, I want rules folder install, so that directory-based rules work.
40. As an Aider/Continue user, I want project rules plus copy fallback, so that non-global tools still work.
41. As a setup user, I want a checklist with Install/Reinstall/Copy per agent, so that I see what is done.
42. As a setup user, I want fail to return a fix prompt to copy, so that I can hand it to any agent.
43. As a safety-first builder, I want never-touch of Windows, SYSTEM, and ancestors hard-coded, so that the freezer can't kill the OS or itself.
44. As a builder, I want lab-rat Notepad-only live tests, so that real Chrome is never touched during dev.
45. As a builder, I want human-only live lid/power/WiFi smoke, so that the agent never saws its own branch.

## Implementation Decisions

- Modules to build: (1) Power plan manager, (2) Freezer plus Zombie reaper, (3) Lid and Battery watchers, (4) Hotspot loop plus Discord notifier, (5) State store plus CLI with frozen status JSON, (6) Install-prompt multi-agent writer, (7) TUI stub Phase 2. Deep testable cores with small stable interfaces: powercfg output parser, freeze eligibility decider, hotspot failover decider, state store read/write, Discord once-per-10min rate limiter, managed prompt block writer.
- Power: clone active plan to Coma scheme on enter, cap processor-max 25 coma / 15 deep, boost off, standby Never, monitor 1 min, lid Do Nothing, keep execution-state required while daemon runs; restore original GUID and delete coma scheme on exit, thaw, lid-open, Ctrl+C, crash, and critical hibernate. State file written before any freeze.
- Freezer: suspend Bloat with resume on thaw, EcoQoS only for fragile list; skip Windows paths, SYSTEM owners, idle/system, never-freeze names, self plus full ancestor chain, and Protected descendants in normal coma; throttle plus fast reap in Deep Coma. Thaw in reverse order, CPU restore second, sub-second target on lid-open.
- Watchers: lid event plus 10s WMI poll fallback; battery poll 60s flipping normal to coma to deep-coma to critical at 20 and 10; lid-open always thaws immediately.
- Hotspot: one goroutine every loopSec doing interface signal parse plus net check; weak threshold relatively-weak; two-strike failover to saved hotspot profile; hold ping under phone timeout; offline flag disables hold; Discord POST only on semi-alive plus missing plus cooldown, never on healthy.
- Status contract frozen: { mode: normal | coma | deep-coma | critical, battery: number, frozen: number, hotspot: ok | weak | missing, why: string }. Coma Check equals status JSON read. Deep Coma discourages browsers with warning text, no hard exit block.
- Install-prompt: idempotent managed block append with backup, per-agent global paths verified during build with copy fallback when moved, bulk file-based install, list returns checklist JSON for TUI, uninstall restores backup. Top list excludes Cursor and Windsurf, excludes legacy Gemini CLI in favor of Antigravity.
- Config: local JSON with hotspot, webhook, thresholds, CPU caps; example committed, real ignored; TUI wizard writes it and offers test buzz; secrets never logged.
- Phasing: Phase 1 backend commands plus install-prompt; Phase 2 fire Bubble Tea TUI reading only status JSON and calling Phase 1 commands; no lock-screen takeover; no seamless zero-drop handoff; no Bluetooth tether; no Tasker or Shortcuts; no virtual display; no auto-spawn fixer (returns fix prompt only).

## Testing Decisions

- Good tests check external behavior only: parsed plan GUID, eligibility decision table, stored and restored state, dry-run table vs real calls, failover decision plus Discord send-once, JSON schema shape, prompt block installed once with backup. No implementation-detail mocks.
- Tested in v1: pure logic (parser, eligibility, state, dry-run), lab-rat freezer (spawn own Notepad, suspend, resume, kill, never touch real desktop), hotspot plus status (decider matrix, cooldown, schema), install-prompt (block write, idempotent reinstall, backup restore, list JSON).
- Prior art: none in repo (empty checkout); new Go table tests plus temp-dir file tests plus mock HTTP for Discord plus mock signal inputs. Human-only live lid, power swap, and WiFi jump stay manual 15s smoke after compile.

## Out of Scope

True seamless zero-drop WiFi to hotspot handoff; Bluetooth tethering or LE wake; Tasker, Shortcuts, or calendar automation; Virtual Display Driver or HDMI dummy; Windows lock or Hello screen takeover; auto-spawning an agent session to repair failed installs (v2); full suites, heavy builds, watch runners, and headless video in Coma Mode; server-hosted state or cloud sync.

## Further Notes

Glossary lives in CONTEXT.md and must be used verbatim: Coma Mode, Deep Coma, Coma Check, Protected Workload, Bloat, Zombie. Stack locked in ADR 0001 Go for backend. Backend 100% before TUI. Phone has no new installs allowed; Discord is the notifier. Webhook handling: private muted channel, max one per 10 min, semi-alive only, auto-delete optional. Config secrets never committed.
