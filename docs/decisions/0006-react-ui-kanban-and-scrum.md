# 6. React UI supporting Kanban and Scrum

- Status: accepted
- Date: 2026-12-26

## Context

The board must support both Kanban and Scrum, chosen per board, and be
controlled per client.

## Decision

Build the UI in **React**. A board carries `mode: kanban | scrum`, configured
per client. Both modes are views over the same task model; only the workflow
differs (continuous flow with WIP limits vs sprints with backlog, estimates,
burndown and velocity).

## Rationale

- One task model, two presentations — no data divergence.
- React is a strong fit for a live board (WebSocket updates).

## Consequences

- Node is required to build the UI (not for the Go backend).
- The UI authenticates via Keycloak (OIDC).
