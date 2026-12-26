# 2. RabbitMQ topic exchange for task distribution

- Status: accepted
- Date: 2026-12-26

## Context

Tasks must be distributed to a dynamic team of machines, routed by client,
specialty and system, so each machine only receives work it can do.

## Decision

Use **RabbitMQ** with a **topic exchange** (`harmony.tasks`). Routing key is
`<client>.<specialty>.<system>`. Workers bind their queue to the patterns their
capabilities allow (e.g. `*.frontend.*`, `acme.#`). A separate `harmony.events`
exchange carries worker events back to the orchestrator. A dead-letter queue
collects tasks rejected too many times.

## Rationale

- Topic routing matches the capability model directly and supports dynamic
  recruitment: a new machine just binds new patterns — no orchestrator change.
- Manual ack + `prefetch = 1` fit long-running, one-at-a-time dev tasks.
- Nack/requeue gives capability-based rejection without losing the task; the DLQ
  surfaces "no capable machine" as a blocked card.

## Consequences

- The queue is transport only; the orchestrator owns board state.
- Consumer timeouts must be raised/disabled for long tasks, with heartbeats for
  progress.
