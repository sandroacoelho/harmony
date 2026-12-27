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

### Harness execution

The worker runs in one of two modes, chosen by `HARMONY_SIMULATE` (default
`true`):

- **Simulated** — emits progress lines and a fake result, with no side effects.
  Useful for demos and for workers without the harness CLIs installed.
- **Real** (`HARMONY_SIMULATE=false`) — for each task the worker:
  1. clones the target repository into a temporary workspace,
  2. checks out a fresh `harmony/<task-id>` branch,
  3. invokes the harness binary (`claude -p`, `opencode run`, `codex exec`)
     with the instruction, streaming output as `progress`,
  4. commits whatever the harness changed, and
  5. pushes the branch when `HARMONY_PUSH=true`.

Fetched credentials are injected as uppercased environment variables (e.g.
`github_token` → `GITHUB_TOKEN`); their values are never logged. A target repo
without a scheme is prefixed with `HARMONY_REPO_BASE` (default `https://`). Real
mode requires the harness CLI on `PATH` and clone/push access to the repo; a
missing binary or unreachable repo fails the task cleanly (it is not lost).

| Variable            | Default     | Purpose                                      |
|---------------------|-------------|----------------------------------------------|
| `HARMONY_SIMULATE`  | `true`      | `false` enables real harness execution.      |
| `HARMONY_REPO_BASE` | `https://`  | Prefix for bare `host/owner/repo` targets.   |
| `HARMONY_PUSH`      | `false`     | Push the work branch to origin after commit. |
| `HARMONY_WORK_ROOT` | temp dir    | Base directory for per-task workspaces.      |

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

## Prebuilt Linux binaries

The [`Build worker`](../.github/workflows/release-worker.yml) GitHub Action
compiles static Linux binaries (no runtime dependencies) for:

| File                          | Target                       |
|-------------------------------|------------------------------|
| `harmony-worker-linux-amd64`  | Ubuntu / x86-64 laptops      |
| `harmony-worker-linux-arm64`  | Raspberry Pi (64-bit OS)     |
| `harmony-worker-linux-armv7`  | Raspberry Pi (32-bit OS)     |

- **Every run** uploads them as artifacts, downloadable from the workflow run
  page (Actions tab). Trigger one manually via *Run workflow*.
- **Tagging a release** (`git tag v0.1.0 && git push origin v0.1.0`) also attaches
  them to the GitHub Release, downloadable by URL.

Run one on a machine:

```bash
chmod +x harmony-worker-linux-arm64
HARMONY_AMQP_URL=amqp://harmony:harmony@<host>:5672/ \
HARMONY_CAPABILITIES=harness=claude,client=acme \
./harmony-worker-linux-arm64
```

## Recruiting a new machine

1. Copy the matching worker binary to the machine (or download it, above).
2. Provide its identity (Keycloak machine credentials) and broker URL.
3. Start it. It self-registers, binds, and begins consuming work it is capable
   of. Nothing else changes.
