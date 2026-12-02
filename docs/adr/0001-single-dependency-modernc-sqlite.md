# ADR 0001: One dependency, modernc.org/sqlite

Status: accepted

## Context

MSG must be small, auditable and easy to build anywhere. Every third-party
module is code we have to trust, update and review. Both the relay and the
client need durable, transactional storage. The usual SQLite driver,
`mattn/go-sqlite3`, needs cgo, which complicates cross-compiling and static
binaries. A server database such as PostgreSQL would add an operational
dependency for a tool meant to run as a single binary.

## Decision

- SQLite is the only datastore, on both the relay and the client.
- It is accessed through `modernc.org/sqlite`, a pure-Go translation of
  SQLite, so every binary builds with `CGO_ENABLED=0`.
- It is the module's **only** direct dependency. Everything else (HTTP,
  JSON, logging, cryptography, flags, tests) comes from the Go standard
  library.
- Only `internal/platform/sqlite` imports the driver. It exposes `*sql.DB`
  handles and driver-independent errors, so the driver could be swapped
  without touching feature code. `internal/archtest` enforces this.
- CI fails if any other direct dependency appears.

## Consequences

- Static binaries for Linux and macOS on amd64 and arm64 from one command.
- The driver is large (a transpiled C library plus `modernc.org/libc`), and
  its latest release sets the minimum Go version (see `docs/DEVIATIONS.md`).
- Some conveniences are written by hand: no ORM, no CLI framework, no
  terminal library (password prompts use a small `ioctl` helper), and
  PBKDF2 instead of Argon2id for password hashing.
- `go test -race` still needs cgo; it is used only for tests.
