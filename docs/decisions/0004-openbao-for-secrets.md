# 4. OpenBao as the central credential registry

- Status: accepted (OpenBao recommended; Infisical tracked as alternative)
- Date: 2026-12-26

## Context

Machines must fetch credentials for environments and tools from a central
registry that guarantees security and token rotation. No secret may live in a
task payload or on a worker's disk.

## Decision

Use **OpenBao** (open source, MPL 2.0; API-compatible fork of HashiCorp Vault)
as the central credential registry. It issues short-lived, task- and
client-scoped credentials, trusts Keycloak JWTs (JWT/OIDC auth), and provides
central rotation/revocation and audit.

## Rationale

- Strong dynamic-secrets + lease model is exactly the requirement.
- Single Go binary; runs on ARM (Raspberry Pi) too.
- Truly open source, unlike Vault (BSL since 2023).

## Alternative

- **Infisical**: richer team UI and machine identities, but heavier to self-host
  (Postgres + Redis). Revisit if the team UI becomes a priority.

## Consequences

- Workers hold only short-lived leases in memory for the task duration.
- Rotating/revoking in OpenBao takes effect everywhere with no per-machine work.
