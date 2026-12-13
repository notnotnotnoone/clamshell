# Clamshell

Windows lid-shut companion that keeps a coding agent alive on battery while everything else sleeps.

## Language

**Coma Mode**:
The lid-shut low-power state where only the agentic session stays usable.
_Avoid_: Monk Mode, clamshell mode, battery saver

**Deep Coma**:
The low-battery stage of Coma Mode where only text work continues and new browsers or servers are blocked.
_Avoid_: power saver, critical mode

**Coma Check**:
A quick read of the current mode at the end of a task to decide whether to ask the user or keep working alone.
_Avoid_: status poll, health check

**Protected Workload**:
The terminal, the coding agent, and anything they spawn, plus the Windows core and networking needed to keep them reachable.
_Avoid_: whitelist, safe list

**Bloat**:
User-space desktop apps left open before lid-close that are not part of the Protected Workload.
_Avoid_: vampires, background tasks

**Zombie**:
A Protected Workload process that outlived its usefulness, like an orphaned headless browser or an idle dev server.
_Avoid_: orphan, leak

## Example

> Dev: "If I close the lid with Discord open and the agent screenshots with Chromium, what happens?"
> Expert: "Discord is Bloat, so Coma Mode freezes it. Chromium was spawned by the agent, so it's Protected Workload and keeps running — unless it becomes a Zombie, then it gets reaped."
