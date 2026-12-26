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
