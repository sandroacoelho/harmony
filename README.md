# Harmony

[![CI](https://github.com/sandroacoelho/harmony/actions/workflows/ci.yml/badge.svg)](https://github.com/sandroacoelho/harmony/actions/workflows/ci.yml)

Harmony is a task orchestrator for a **distributed team of machines**. Humans and
agents create software-development tasks on a web board (Kanban or Scrum); the
orchestrator distributes them through RabbitMQ; and worker machines (Linux,
macOS or Windows — including a Raspberry Pi) pick up the tasks they are capable
of and execute them with a code-agent harness (`claude`, `opencode`, `codex`).

> This repository is a **monorepo**. The backend (orchestrator API and worker
> client) is written in **Go**; the web UI is written in **React**. All code and
> documentation are in English.

## Why this shape

- **RabbitMQ topic exchange** routes each task by `client / specialty / system`,
  so a machine only receives work it advertises capabilities for.
- **Go everywhere in the backend** means each worker ships as a single static
  binary that cross-compiles to Linux, macOS and Windows (amd64 and arm64).
  Recruiting a new machine is "copy a binary and run it".
- **Keycloak** is the single identity plane for people and machines.
- **OpenBao** is the central credential registry: workers fetch short-lived,
  task-scoped credentials at run time; nothing long-lived is stored on a worker.

See [`docs/architecture.md`](docs/architecture.md) for the full picture and
[`docs/decisions/`](docs/decisions) for the rationale behind each choice.

## Repository layout

```
harmony/
├── api/        Orchestrator: REST + WebSocket, publishes tasks, consumes events
├── worker/     Worker client: consumes tasks, runs a harness, reports events
├── pkg/        Shared Go types (task, event, capability contracts)
├── web/        React UI (Kanban / Scrum board)
├── deploy/     docker-compose stack, Dockerfiles, seeds
└── docs/       Specification and architecture decision records
```

## Quick start (local)

Requires Docker (with Compose). The core profile runs the orchestrator, one
worker (in simulated-harness mode) and the UI against RabbitMQ:

```bash
cd deploy
docker compose up --build
```

- Web UI: http://localhost:5173
- Orchestrator API: http://localhost:8080
- RabbitMQ management: http://localhost:15672 (user `harmony` / pass `harmony`)

To bring up the full identity and secrets stack as well:

```bash
docker compose --profile full up --build
```

See [`docs/local-development.md`](docs/local-development.md) for details,
profiles and ports.

## Status

Walking skeleton: a task created in the UI travels through RabbitMQ, is picked
up by a worker that validates capabilities and runs a **simulated** harness, and
the result flows back to the board over WebSocket. Keycloak, OpenBao and
Postgres are provisioned in the compose stack and specified in the docs; wiring
them into the code is the next increment.
