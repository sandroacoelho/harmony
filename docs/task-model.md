# Harmony — Task Model

The task is the core contract shared between the UI, the orchestrator and the
workers. The canonical Go types live in [`pkg/task`](../pkg/task).

## Task

| Field                  | Type                 | Notes                                               |
|------------------------|----------------------|-----------------------------------------------------|
| `id`                   | UUID                 | Assigned by the orchestrator.                       |
| `client_id`            | string               | Owning tenant. Central to isolation and routing.    |
| `board_id`             | string               | Board the task belongs to.                          |
| `title`                | string               | Short human-readable summary.                       |
| `harness`              | enum                 | `claude` \| `opencode` \| `codex`.                  |
| `target_repository`    | string               | Repository (URL or identifier) where work happens.  |
| `instruction`          | string               | The instruction the harness executes.               |
| `required_capabilities`| Capability[]         | What a worker must have to run this task.           |
| `specialty`            | string               | e.g. `frontend`, `backend`, `infra` — routing.      |
| `system`               | string               | Target system within the client — routing.          |
| `status`               | enum                 | See lifecycle below.                                |
| `assigned_worker`      | string \| null       | Worker currently executing it.                      |
| `result`               | TaskResult \| null   | Branch/PR/logs on completion.                       |
| `rejection_count`      | int                  | Times requeued due to capability mismatch.          |
| `created_by`           | string               | Human or agent identity.                            |
| `created_at`           | timestamp            |                                                     |
| `updated_at`           | timestamp            |                                                     |

**Routing key** published to the topic exchange:
`<client_id>.<specialty>.<system>`.

## Lifecycle (status)

```
backlog → queued → assigned → in_progress → review → done
                 ▲         │
                 └─────────┘  (rejected: requeued for another worker)
                              (blocked: dead-lettered, needs a human)
```

- `backlog` — created, not yet dispatched (Scrum: product backlog).
- `queued` — published to the exchange, waiting for a worker.
- `assigned` — a worker accepted it (capabilities matched).
- `in_progress` — the harness is running.
- `review` — awaiting human approval of the result (merge/PR).
- `done` — approved/complete.
- `blocked` — dead-lettered after repeated rejections; no capable worker.

## Events

Workers publish events; the orchestrator consumes them, updates state and
broadcasts to UIs. Every event carries `task_id` (correlation) and `worker`.

| Event        | Meaning                                                   |
|--------------|-----------------------------------------------------------|
| `registered` | Worker joined the team (carries its capabilities).        |
| `heartbeat`  | Worker is alive; reports idle/busy.                       |
| `started`    | Worker began executing a task.                            |
| `progress`   | Streaming log line / percentage.                          |
| `completed`  | Task finished successfully (carries result).              |
| `failed`     | Task failed during execution (carries error).             |
| `rejected`   | Worker could not run the task (carries missing capability)|

## Capability

A capability is a `kind` + `value` pair, e.g.:

- `harness=claude`, `harness=codex`
- `repo=github.com/acme/web`
- `system=billing`
- `os=linux`, `arch=arm64`
- `client=acme`
- `tool=docker`

A worker advertises a set of capabilities; a task requires a set. The worker can
run the task only if it holds **every** required capability.

## Kanban vs Scrum

Both modes are views over the same tasks; the workflow differs:

- **Kanban**: continuous flow, configurable columns, WIP limits, cycle time.
- **Scrum**: sprints (time-boxed), product vs sprint backlog, estimates
  (story points), burndown and velocity. The board shows the active sprint.

The board carries `mode: kanban | scrum` and is configured per client.
