# Harmony — Requirements

This document captures the agreed requirements for Harmony. It is the source of
truth for scope; implementation follows the decisions in
[`decisions/`](decisions).

## 1. Purpose

Orchestrate a **distributed team of machines** that execute software-development
tasks. Tasks are created by humans or by other agents, scheduled through a
message broker, and executed on worker machines using code-agent harnesses.

## 2. Functional requirements

### 2.1 Tasks
- A task carries explicit, self-contained instructions:
  - the **harness** to run (`claude`, `opencode`, `codex`);
  - the **target repository** where the work happens;
  - the **instruction** text itself;
  - the **required capabilities** (harness, repository access, tools, client);
  - the owning **client** and routing metadata.
- Tasks have a lifecycle reflected on the board (see
  [`task-model.md`](task-model.md)).

### 2.2 Distribution
- Tasks are distributed through a **RabbitMQ topic exchange**.
- Routing is by **client / specialty / system**; workers bind to the routing
  keys matching their capabilities.
- One task is processed per worker at a time (long-running work).

### 2.3 Team of machines (workers)
- **Dynamic recruitment**: a new machine can join at any time, self-register with
  its capabilities, and start consuming — with no orchestrator reconfiguration.
- Workers may run on **Linux, macOS or Windows** (amd64 or arm64, incl. a
  Raspberry Pi).
- **Presence / heartbeat**: the team view shows which machines are online, busy
  or idle. If a machine drops, its unfinished tasks return to the queue.
- **Capability-based rejection**: if a worker lacks a capability a task requires
  (detectable only at run time), it rejects the task **before acknowledging**;
  the task is requeued for another capable worker, with the reason recorded.
  After a bounded number of rejections with no capable machine, the task is
  dead-lettered and shown as **blocked** on the board.

### 2.4 Web UI
- A **React** web application.
- Each board operates in **Kanban** or **Scrum** mode (chosen per board).
- Humans and agents create and track tasks; the board updates in real time.
- A team view shows machines and their capabilities.

### 2.5 Multi-tenancy
- Everything is scoped **by client**: `Client → Boards/Projects → Tasks`.
- Board mode, columns, backlog, sprints, credentials and routing are controlled
  per client, with isolation between tenants.

### 2.6 Identity and access
- **Keycloak** provides authentication and role-based access control for people
  (OIDC Authorization Code + PKCE in the UI) and machine identities for workers.
- Roles/groups map to per-client permissions.

### 2.7 Credential registry
- A **central credential registry** (OpenBao, open source) issues short-lived,
  task- and client-scoped credentials to workers at run time.
- No secrets travel in the task payload or persist on a worker's disk.
- Central rotation/revocation; access is audited.

### 2.8 Local development
- The whole application can be brought up locally with **Docker Compose**.
- A seed provisions broker topology, identity realm/roles and registry policies
  so the stack is usable on first boot.
- Compose **profiles** separate a minimal core from the full identity+secrets
  stack.
- The local worker runs a **simulated** harness (or mounts a host harness
  binary), since real harnesses and credentials live on the team's machines.

## 3. Non-functional requirements

- **Simple and robust** backend language → Go (see
  [`decisions/0001-use-go-for-backend.md`](decisions/0001-use-go-for-backend.md)).
- **Portability**: worker is a single static binary per OS/arch.
- **Security**: least privilege across the client dimension; short-lived
  credentials; full audit trail.
- **Observability**: task state, worker presence and rejection reasons are
  visible on the board and in logs.

## 4. Open decisions

Tracked so they are not forgotten; to be resolved during detailed design.

1. **Machines across clients**: shared (filtered by capability) vs dedicated to
   specific clients.
2. **Keycloak tenancy**: one realm with per-client roles/groups vs one realm per
   client.
3. **Registry**: OpenBao (recommended) vs Infisical (richer team UI).
4. **Local worker**: simulated harness vs mounting the host harness binary.
5. **Persistence**: in-memory store (skeleton) → Postgres (production).
