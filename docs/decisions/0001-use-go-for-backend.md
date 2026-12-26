# 1. Use Go for the backend (API and workers)

- Status: accepted
- Date: 2026-12-26

## Context

The backend must be **simple and robust** and run worker clients on many
heterogeneous machines (Linux, macOS, Windows; amd64 and arm64, including a
Raspberry Pi) that can be recruited dynamically.

## Decision

Write the orchestrator API and the worker client in **Go**.

## Rationale

- Small, simple language; statically typed and compiled (robust).
- First-class concurrency (goroutines/channels) suits queue consumers and
  orchestration.
- **Single static binary** that cross-compiles to every target OS/arch —
  recruiting a machine is "copy a binary and run it", with no runtime to install.
- Mature ecosystem: `amqp091-go` (RabbitMQ), `pgx` (Postgres), OIDC and OpenBao
  clients.

## Alternatives

- **Python**: simplest to prototype and already present everywhere, but weaker
  typing and heavier per-machine deployment (interpreter + venv + deps).
- **Elixir**: excellent for distributed orchestration (OTP), but a steeper
  learning curve and smaller ecosystem than "simple".

## Consequences

- We lose TypeScript end-to-end type sharing with the React UI. The shared
  task/event contract is defined once (OpenAPI/JSON Schema) and generated for
  both Go and the UI.
- The web UI remains React; Node is required only to build it.
