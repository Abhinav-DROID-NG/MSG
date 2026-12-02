# ADR 0004: Feature-sliced package layout

Status: accepted

## Context

MSG is meant to grow by adding features (see `docs/ROADMAP.md`) without
restructuring. Layer-first layouts (`handlers/`, `services/`, `models/`)
spread one feature across the whole tree, so every change touches many
packages and the boundaries between features blur.

## Decision

- Code is grouped by feature: `internal/server/{account,contacts,messaging,
  janitor}` and `internal/client/{account,contacts,messaging}`.
- Inside a feature, dependencies point one way: `handler` (HTTP or CLI) →
  `service` (rules) → `store` (SQL). Services declare the small store
  interfaces they need; tests substitute fakes.
- Shared code lives in `proto` (wire format), `mcrypto` (cryptography),
  `platform` (SQLite, clock, logging), `server/httpx` and the client's
  `api`, `keystore` and `localdb` packages.
- Features never import each other. Only `cmd/*`, `internal/server/app.go`
  and `internal/cli/app.go` wire several features together. Routes and CLI
  commands are added to lists in those files.
- `internal/archtest` parses every import and enforces these rules in CI.

## Consequences

- A new feature is a new folder plus one line in a wiring file; the
  "How to add a feature" recipe in `CONTRIBUTING.md` walks through it.
- Some small duplication between features (for example, two stores reading
  the `users` table) is accepted in exchange for independence.
- Cross-feature needs on the client (messaging needs contacts' key pinning)
  go through interfaces declared by the consumer and wired in `cli/app.go`.
