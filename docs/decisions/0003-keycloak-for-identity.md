# 3. Keycloak for identity and access

- Status: accepted
- Date: 2026-12-26

## Context

Harmony needs user and role management, and a verifiable identity for machines,
across multiple clients (tenants).

## Decision

Use **Keycloak** (open source, Apache 2.0) as the single identity plane. People
log in to the UI via OIDC (Authorization Code + PKCE). Workers use machine
identities (service accounts). Roles/groups map to per-client permissions.

## Rationale

- Standard OIDC/OAuth2; no bespoke auth in the orchestrator.
- One issuer for people and machines; OpenBao can trust its JWTs.
- Open source and self-hostable.

## Open point

One realm with per-client roles/groups vs one realm per client — resolved in
detailed design (see `requirements.md` §4).

## Consequences

- Keycloak runs as a container (JVM), on the orchestrator side rather than on
  the Pi.
