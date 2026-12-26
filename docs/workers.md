# Harmony — Workers & the Team

A worker is a single Go binary that turns a machine into a member of the team.

## Lifecycle

1. **Join / self-register** — on start the worker publishes a `registered` event
   with its identity and capabilities (name, OS/arch, harnesses, accessible
   repositories/systems, client scopes). No orchestrator change is required.
2. **Bind** — it binds its queue to the routing patterns it can serve (derived
   from its capabilities), so it only receives relevant tasks.
3. **Consume** — one task at a time (`prefetch = 1`), because dev tasks are long.
4. **Heartbeat** — periodic `heartbeat` events report idle/busy; presence is
   shown on the board. If the worker dropps, unacked tasks return to the queue.

## Per-task handling

```
receive task
   ├─ validate required_capabilities ⊆ own capabilities
   │     └─ if not: emit `rejected` (reason) + nack/requeue   → another worker
   ├─ emit `started`
   ├─ fetch task-scoped credentials from OpenBao
   ├─ run harness in target repository, stream `progress`
   ├─ emit `completed` (result) ─ or ─ `failed` (error)
   └─ ack
```

### Capability-based rejection
Routing is the first filter, but some requirements are only knowable at run time
(a missing tool, lost repo access, a revoked client scope). The worker rejects
**before ack** so the task is never lost. A `rejection_count` header bounds
retries; past the threshold the task is dead-lettered and shown as `blocked`.

## Cross-platform

The same code builds for every target:

| OS      | Arch          | Example machine        |
|---------|---------------|------------------------|
| linux   | amd64, arm64  | Ubuntu laptop, Pi      |
| darwin  | amd64, arm64  | Intel / Apple-silicon Mac |
| windows | amd64, arm64  | Windows laptop         |

```bash
# Cross-compile examples (from repo root)
GOOS=linux   GOARCH=arm64 go build -o bin/harmony-worker-linux-arm64 ./worker
GOOS=darwin  GOARCH=arm64 go build -o bin/harmony-worker-darwin-arm64 ./worker
GOOS=windows GOARCH=amd64 go build -o bin/harmony-worker-windows-amd64.exe ./worker
```

Portability rules in the code:
- No assumption of `/bin/sh`; the harness is invoked per-OS.
- File paths via `path/filepath`.
- `os` and `arch` are part of the advertised capabilities, so a task can even
  require a specific platform.

## Running as a background service

- **Linux**: a `systemd` unit.
- **macOS**: a `launchd` agent.
- **Windows**: a Windows Service wrapper.

The binary is identical across all three; only the service definition differs.

## Recruiting a new machine

1. Copy the matching worker binary to the machine.
2. Provide its identity (Keycloak machine credentials) and broker URL.
3. Start it. It self-registers, binds, and begins consuming work it is capable
   of. Nothing else changes.
