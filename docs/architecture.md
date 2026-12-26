# Harmony — Architecture

## Overview

```
          create / track tasks (OIDC via Keycloak)
   ┌───────────────────────────────────────────────┐
   │                 Web UI (React)                  │
   │            Kanban / Scrum board                 │
   └───────────────┬─────────────────▲──────────────┘
         REST      │                 │  WebSocket (live updates)
                   ▼                 │
   ┌───────────────────────────────────────────────┐
   │            Orchestrator API (Go)                │
   │  state store · publishes tasks · consumes events│
   └──────┬───────────────────────────▲─────────────┘
          │ publish (topic exchange)   │ events
          ▼                            │
   ┌───────────────────────────────────────────────┐
   │                   RabbitMQ                      │
   │  exchange: harmony.tasks (topic)                │
   │  routing key: <client>.<specialty>.<system>     │
   │  queues bound per capability · DLQ for blocked  │
   └──────┬───────────────┬───────────────┬──────────┘
          ▼               ▼               ▼
   ┌────────────┐  ┌────────────┐  ┌────────────┐
   │  Worker A  │  │  Worker B  │  │  Worker C  │   ... recruited at will
   │ Linux/arm  │  │ macOS      │  │ Windows    │
   │ runs harness (claude / opencode / codex)      │
   └─────┬──────┘  └─────┬──────┘  └─────┬────────┘
         │ fetch task-scoped, short-lived credentials
         ▼
   ┌───────────────┐        ┌───────────────┐
   │   OpenBao     │◀──trust─│   Keycloak    │
   │  credentials  │  JWT    │   identity    │
   └───────────────┘        └───────────────┘
```

## Components

### Web UI (`web/`, React)
Renders a board per client in Kanban or Scrum mode. Creates tasks (harness,
target repository, instruction, required capabilities) and shows live state via
WebSocket. Authenticates against Keycloak (OIDC).

### Orchestrator API (`api/`, Go)
- **REST**: create and query tasks/boards.
- **WebSocket**: pushes task and worker events to connected UIs.
- **Publisher**: publishes each task to the `harmony.tasks` topic exchange using
  the routing key `<client>.<specialty>.<system>`.
- **Event consumer**: consumes worker events (`registered`, `heartbeat`,
  `started`, `progress`, `completed`, `failed`, `rejected`), updates the store
  and broadcasts to UIs.
- **State store**: an interface (`Store`). The skeleton uses an in-memory
  implementation; Postgres is the production implementation.

### RabbitMQ
- `harmony.tasks` — **topic** exchange for task distribution.
- Per-capability queues bound with patterns (e.g. `*.frontend.*`, `acme.#`).
- `harmony.events` — exchange workers publish events to; the orchestrator
  consumes it.
- A dead-letter queue collects tasks rejected too many times (blocked).

### Workers (`worker/`, Go)
Single static binary. On start it **self-registers** (name, OS/arch, available
harnesses, accessible repositories/systems, client scopes) and binds its queue
to the routing patterns it can serve. Per task it:
1. validates the task's required capabilities against its own;
2. if unmet, **rejects** (nack/requeue) before ack and reports the reason;
3. otherwise fetches task-scoped credentials from OpenBao, runs the harness in
   the target repository, streams progress events, and acks on completion.

### Keycloak
Single identity plane. People log in to the UI via OIDC. Workers authenticate
with machine identities (service accounts). The orchestrator validates JWTs and
enforces per-client permissions.

### OpenBao
Central credential registry. Trusts Keycloak-issued JWTs (JWT/OIDC auth) and
issues short-lived, task- and client-scoped credentials. Central rotation and
revocation; access is audited.

## Key flows

**Task creation → execution**
1. UI `POST /api/tasks` → orchestrator stores it (`queued`) and publishes to
   `harmony.tasks` with routing key `<client>.<specialty>.<system>`.
2. A capable worker receives it, validates capabilities, reports `started`.
3. Worker fetches credentials, runs the harness, streams `progress`.
4. Worker reports `completed` (branch/PR/logs) and acks.
5. Orchestrator updates the store and pushes the change to UIs; the card moves.

**Rejection → re-routing**
- Worker lacks a capability → `rejected` event + nack/requeue.
- Another capable worker picks it up. After N rejections → DLQ → card `blocked`.

**Human-in-the-loop (Scrum/Kanban review)**
- The `review` column holds a task until a human approves the merge/PR.

## Design principles

- The queue is **transport**, not memory: the orchestrator owns board state.
- **Capabilities** are the contract between tasks and machines; routing is the
  first filter, run-time rejection is the safety net.
- **No secret** is ever in a task payload or on a worker's disk.
- The worker is **OS-agnostic** and ships as one binary per OS/arch.
