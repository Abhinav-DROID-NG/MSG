# Deviations from the build specification

Each entry states what differs from the original specification and why.

## 1. The Go version directive is 1.26, not 1.24

The specification asks for "Go 1.24 or newer" and for `modernc.org/sqlite`
pinned to its latest tagged release. The latest release at build time,
v1.63.0, declares `go 1.26.0` in its own `go.mod`, so `go get` raised this
module's `go` directive to `1.26.0`. Building MSG therefore needs Go 1.26 or
newer. Pinning an older driver release would have broken the "latest tagged
release" requirement instead.

## 2. `Command` and `Env` live in `internal/cli/commands/command.go`

The specification places the `Command` interface in `internal/cli/command.go`
and the commands in `internal/cli/commands/`, with `internal/cli/app.go`
holding the registry. The commands must refer to `Command`'s `Env` type and
`app.go` must import the commands, so keeping `Command` in package `cli`
would make an import cycle (`cli` → `cli/commands` → `cli`). The interface
(exactly as specified) and `Env` are therefore declared in
`internal/cli/commands/command.go`. `internal/cli/app.go` still owns the
registry, global flags, exit codes and wiring.

## 3. The unlock cache file name includes a hash of the data directory

The specification names the cache `$XDG_RUNTIME_DIR/msg/key`. With one fixed
file name, two data directories on the same machine (two `--home` values,
or the two users in `scripts/e2e.sh`) would overwrite each other's cached
key. The file is therefore `$XDG_RUNTIME_DIR/msg/key-<first 8 bytes of
SHA-256(absolute data directory), hex>`. Mode, location, fallback directory
and the 8-hour lifetime are as specified.

## 4. Inbox items carry `seq` and `from_username`

`GET /v1/inbox` returns `{"messages":[{"seq","from_username","envelope"}]}`
rather than bare envelopes. Envelopes identify the sender only by user ID,
but the only lookup endpoint the specification defines is
`GET /v1/users/{username}`. `from_username` lets a client fetch and pin an
unknown sender's bundle, and the client checks that the returned user ID
equals the envelope's signed `from`, so a lying relay gains nothing. `seq`
is the queue order. Both are documented in `docs/PROTOCOL.md`.

## 5. `sqlite.Migrate` returns the number of migrations applied

The specified signature is `Migrate(ctx, pair, fs.FS)`. It returns
`(int, error)` so that `msgd migrate` and `msgd serve` can report how many
migrations they applied. The behaviour (one transaction per file, tracked in
`schema_migrations`, refusing a newer schema) is as specified.

## 6. `msgd serve` also applies pending migrations

`msgd migrate` exists as specified. `msgd serve` additionally applies
pending migrations at startup, so a fresh deployment works with one
command. Each migration is transactional, and a binary still refuses a
schema newer than it knows. `docs/OPERATIONS.md` recommends running
`migrate` explicitly before starting an upgraded binary.

## 7. Fuzzing runs for 60 seconds locally and 10 seconds in CI

Each fuzz target (`FuzzOpen`, `FuzzUnpad`, `FuzzDecodeEnvelope`) ran for 60
seconds with no findings before release (`make fuzz`). CI runs each one for
10 seconds as a smoke test (`make fuzz FUZZTIME=10s`), to keep CI time
reasonable.
