# 5. Monorepo structure

- Status: accepted
- Date: 2026-12-26

## Context

The system has several parts (API, workers, web UI, shared contract, deploy
assets) that evolve together.

## Decision

Keep everything in a single repository (**monorepo**):

```
api/      Orchestrator (Go)
worker/   Worker client (Go)
pkg/      Shared Go types (task/event/capability contract)
web/      React UI
deploy/   docker-compose, Dockerfiles, seeds
docs/     Specification and decisions
```

A single Go module at the repository root covers `api`, `worker` and `pkg`. The
`web/` app has its own Node toolchain.

## Rationale

- One place for the shared task/event contract; API and worker import `pkg`
  directly.
- Atomic changes across components; one history and one issue tracker.
- Simple local development via a single `docker compose up`.

## Consequences

- Mixed toolchains (Go + Node) in one repo; CI builds each area.
