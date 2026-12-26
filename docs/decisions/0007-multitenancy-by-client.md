# 7. Multi-tenancy by client

- Status: accepted
- Date: 2026-12-26

## Context

Boards and everything under them must be controlled per client, with isolation
between clients.

## Decision

Model the hierarchy as `Client → Boards/Projects → Tasks`. `client_id` is a
central dimension in the data model, the routing key
(`<client>.<specialty>.<system>`), access control (Keycloak roles) and credential
scoping (OpenBao).

## Rationale

- A single dimension carries tenancy through data, routing, auth and secrets —
  consistent isolation everywhere.

## Open point

Machines shared across clients (filtered by capability) vs dedicated to specific
clients — resolved in detailed design (see `requirements.md` §4).

## Consequences

- Every query, event and credential request is scoped by `client_id`.
