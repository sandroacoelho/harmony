# Harmony — Security & Identity

Harmony uses a single identity plane and a central credential registry:

```
Keycloak (who you are)  →  OpenBao (what you may fetch, for how long)  →  worker
```

## Keycloak — identity and access

- **People** authenticate to the UI with OIDC **Authorization Code + PKCE**. The
  orchestrator validates the JWT and enforces per-client permissions.
- **Machines (workers)** authenticate with machine identities (service accounts
  / client-credentials), so a worker has a verifiable identity too.
- **Roles/groups** map to the per-client access model
  (`Client → Boards → Tasks`).
- No passwords are stored by the orchestrator.

**Tenancy (open decision):** one realm with per-client roles/groups (simpler to
operate) vs one realm per client (stronger isolation). Tracked in
[`requirements.md`](requirements.md) §4.

## Authorization — roles and per-client scope

Authentication proves *who* the caller is; authorization decides *what* they may
see and do. The API derives an identity from each verified token:

- **Realm roles** come from the token's `realm_access.roles`.
- **Client binding** comes from a `client` (single) or `clients` (list) claim,
  populated from a Keycloak user attribute by a protocol mapper on the
  `harmony-web` client.

Enforcement:

| Role | Tasks visible (`GET /api/tasks`, WebSocket) | Create (`POST /api/tasks`) |
| --- | --- | --- |
| `admin` | all clients | any client |
| `member` | only their bound clients | only their bound clients (defaults to their client; `403` otherwise) |

The WebSocket snapshot and every live `task` broadcast are filtered per
connection, so a member never receives another client's updates even in real
time. When the API runs without `HARMONY_OIDC_ISSUER` (core profile) there is no
identity and all endpoints are open, unchanged.

Demo users in the local realm (local-dev passwords only):

| User | Password | Role | Client |
| --- | --- | --- | --- |
| `sandro` | `harmony` | `member` | `acme` |
| `maria` | `harmony` | `admin` | — |

For local testing the `harmony-web` client has direct access grants enabled, so
a user token can be minted with a password grant; production should rely on the
PKCE browser flow only.

## OpenBao — central credential registry

- Open-source (MPL 2.0) fork of Vault; single Go binary, runs on ARM too.
- **Dynamic, short-lived secrets**: a worker receives credentials generated on
  demand with a lease that expires automatically.
- **Trusts Keycloak** via the JWT/OIDC auth method, so the same issuer covers
  people and machines.
- **Scoping**: credentials are issued **per task and per client** (least
  privilege across the tenant dimension).
- **Rotation / revocation** are central: rotating in OpenBao invalidates
  everywhere without touching each machine.
- **Audit**: every credential fetch (who, when, which task) is logged.

## Integration status

The full identity plane is implemented end to end and verified against the local
`full` profile:

- **UI → Keycloak.** The React app runs an OIDC **Authorization Code + PKCE**
  flow (`oidc-client-ts`, client `harmony-web`). It attaches the access token as
  `Authorization: Bearer` on REST calls and as an `?access_token=` query
  parameter on the WebSocket (browsers cannot set WS headers). Login is gated on
  `VITE_OIDC_AUTHORITY`, so the core profile still runs with no Keycloak.
- **API → Keycloak.** When `HARMONY_OIDC_ISSUER` is set the API verifies every
  JWT (`github.com/coreos/go-oidc`) and rejects unauthenticated requests with
  `401`; only `GET /healthz` stays open. Verifier init retries so the API can
  start before Keycloak is ready.
- **Worker → Keycloak → OpenBao.** The worker obtains a machine token from
  Keycloak (`client_credentials`, client `harmony-worker`), logs in to OpenBao's
  **JWT auth method**, and receives a short-lived, per-client token. It then
  fetches the client-scoped credential from the KV v2 path
  `secret/data/harmony/<client>` just before running the task. If the path is
  missing the task fails rather than running blind. Secret **values** are never
  logged or placed in task payloads — only the credential names are reported.

The OpenBao JWT role validates the token issuer (stable frontend URL), the
audience (`account`, Keycloak's default), and `azp = harmony-worker`, and grants
a 10-minute token carrying the read-only `harmony-worker` policy.

### Enable it locally

```bash
cd deploy
# bring up the full stack with identity enabled
HARMONY_OPENBAO_ENABLED=true HARMONY_OPENBAO_AUTH=jwt \
HARMONY_OIDC_ISSUER=http://localhost:8081/realms/harmony \
HARMONY_OIDC_DISCOVERY_URL=http://keycloak:8081/realms/harmony \
VITE_OIDC_AUTHORITY=http://localhost:8081/realms/harmony \
docker compose --profile full up -d --build

# configure OpenBao to trust Keycloak (one-time, idempotent)
docker compose exec -T openbao sh -s < openbao/bootstrap.sh

# seed a demo credential for client "acme"
docker compose exec -e BAO_ADDR=http://127.0.0.1:8200 -e BAO_TOKEN=harmony \
  openbao bao kv put secret/harmony/acme github_token=ghp_demo api_key=demo
```

Open the UI at <http://localhost:5173> and sign in as the demo user
`sandro` / `harmony`.

## Invariants

1. **No secret in a task payload.** A task references *which* credential/scope it
   needs; the worker fetches it at run time.
2. **No long-lived secret on a worker's disk.** Only short-lived leases held in
   memory for the duration of the task.
3. **Isolation by client.** A worker only ever receives credentials for the
   client of the task it is executing.
4. **Everything is auditable.** Identity (Keycloak) and credential access
   (OpenBao) both produce audit trails.

## Alternative considered

**Infisical** — open-source secrets manager with a richer team UI and machine
identities. Heavier to self-host (Postgres + Redis). Kept as the alternative to
OpenBao; see [`decisions/0004-openbao-for-secrets.md`](decisions/0004-openbao-for-secrets.md).
