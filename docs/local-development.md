# Harmony — Local Development

The whole stack runs locally with Docker Compose. Files live in
[`deploy/`](../deploy).

## Prerequisites

- Docker with Compose v2.
- For running outside containers: Go 1.27+ and Node 20+.

## Profiles

Compose uses profiles so you only run what you need.

| Profile   | Services                                                        |
|-----------|-----------------------------------------------------------------|
| *(core)*  | `rabbitmq`, `api`, `worker`, `web`                              |
| `full`    | core **plus** `postgres`, `keycloak`, `openbao`                 |

```bash
cd deploy

# Core: UI → API → RabbitMQ → worker (simulated harness)
docker compose up --build

# Full: also identity (Keycloak) and secrets (OpenBao) + Postgres
docker compose --profile full up --build
```

## Task persistence

The API keeps board state in memory by default, so tasks reset when it
restarts. Set `HARMONY_DATABASE_URL` to persist tasks in Postgres instead; the
`full` profile already runs the database. The API creates its schema on start
and retries until Postgres is reachable. Workers stay in memory either way —
they re-register on reconnect.

```bash
cd deploy
HARMONY_DATABASE_URL=postgres://harmony:harmony@postgres:5432/harmony \
  docker compose --profile full up -d --build
```

## Ports

| Service              | URL / port                      | Credentials             |
|----------------------|---------------------------------|-------------------------|
| Web UI               | http://localhost:5173           | —                       |
| Orchestrator API     | http://localhost:8080           | —                       |
| RabbitMQ (AMQP)      | localhost:5672                  | `harmony` / `harmony`   |
| RabbitMQ management  | http://localhost:15672          | `harmony` / `harmony`   |
| Postgres (`full`)    | localhost:5432                  | `harmony` / `harmony`   |
| Keycloak (`full`)    | http://localhost:8081           | `admin` / `admin`       |
| OpenBao (`full`)     | http://localhost:8200           | dev root token `harmony`|

## Seeds

On first boot, seed steps provision:
- **RabbitMQ**: the `harmony.tasks` (topic) and `harmony.events` exchanges and
  the demo queues.
- **Keycloak** (`full`): a `harmony` realm, a UI client and demo roles.
- **OpenBao** (`full`): a demo policy and the JWT/OIDC auth backend trusting
  Keycloak.
- **API catalog**: demo clients (`acme`, `globex`, `default`) and boards
  (Acme Web/Kanban, Acme Sprint/Scrum, …) are upserted on start.

> Seeds are for local development only. They use weak, well-known credentials and
> must never be used in production.

## Running pieces outside Docker

Useful while developing a single component:

```bash
# Orchestrator API
go run ./api

# A worker (simulated harness) with some capabilities
HARMONY_WORKER_NAME=dev-mac \
HARMONY_CAPABILITIES=harness=claude,harness=codex,client=acme \
go run ./worker

# Web UI
cd web && npm install && npm run dev
```

Environment variables are documented in each component's `main.go` and in
[`.env.example`](../.env.example).

## Tests

```bash
go test ./...
```

Unit tests cover the store (task lifecycle, worker events, catalog, seed),
the identity/authorization rules, and the API's role- and client-scoping
(`httptest`), plus the task/board helpers.
