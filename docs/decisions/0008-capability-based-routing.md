# 8. Capability-based routing and rejection

- Status: accepted
- Date: 2026-12-26

## Context

Machines are heterogeneous and recruited dynamically. Tasks must reach a machine
that can actually run them, and the system must cope when none can.

## Decision

Each worker advertises a set of **capabilities** (harnesses, repo/system access,
OS/arch, client scopes, tools). A task declares **required capabilities**.

- **Routing (first filter):** workers bind queues to the routing-key patterns
  their capabilities permit, so most mismatches never reach them.
- **Rejection (safety net):** if a received task needs a capability the worker
  lacks (knowable only at run time), the worker emits `rejected` and
  nacks/requeues **before ack**, so another capable worker can take it.
- **Blocked:** after a bounded number of rejections the task is dead-lettered
  and shown as `blocked`, with the recorded reason, for a human to act.

## Rationale

- Dynamic recruitment works with zero orchestrator reconfiguration.
- Tasks are never silently lost; "no capable machine" is made visible.

## Consequences

- Requires a `rejection_count` bound and a dead-letter queue.
- Rejection reasons are surfaced on the board and in the audit log.
