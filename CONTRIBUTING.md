# Contributing to MSG

MSG is designed so that you add a feature by copying an existing one and
touching only the files that feature needs. This guide covers setup, the
conventions, the import rules, and a step-by-step recipe that uses the
`contacts` feature as its worked example.

## Setup

- Go 1.26 or newer (see `docs/DEVIATIONS.md` for why it is not 1.24).
- `gcc`, only for `make race`. The race detector needs cgo, but MSG's
  binaries never do.
- Nothing else. The module has exactly one dependency,
  `modernc.org/sqlite`, and CI fails if a second direct dependency appears.

```sh
git clone https://github.com/Abhinav-DROID-NG/MSG && cd MSG
make all        # fmt, vet, test, build
```

## Make targets

| Target | What it does |
|---|---|
| `make build` | `bin/msgd` and `bin/msg`, static, with the version stamped in |
| `make test` | All tests with `CGO_ENABLED=0` |
| `make race` | All tests with the race detector (`CGO_ENABLED=1`) |
| `make vet` | `go vet ./...` |
| `make fmt` | Fails if `gofmt -l .` prints anything |
| `make cover` | Coverage gate: total ≥ 75%, `mcrypto` and `platform/sqlite` ≥ 90% |
| `make fuzz` | Every fuzz target for `FUZZTIME` (default 60s) |
| `make e2e` | `scripts/e2e.sh`: real binaries, real relay, two users, every command |
| `make release` | Static binaries for linux/darwin × amd64/arm64 in `dist/` |
| `make clean` | Removes build output |

Before you push, run `make fmt vet race cover e2e`.

## Conventions

- **Feature-sliced packages.** Code is grouped by feature. Each server
  feature has `handler.go` (HTTP) → `service.go` (rules) → `store.go`
  (SQL). Handlers never touch SQL, and stores never see HTTP.
- **Consumer-defined interfaces.** A service declares the small store or
  API interface it needs, and tests pass fakes.
- **Wiring in one place.** Only `cmd/*/main.go`, `internal/server/app.go`
  and `internal/cli/app.go` construct and connect features. The one
  allowed `init()` side effect is the driver import in
  `internal/platform/sqlite`.
- **No package-level mutable state.** Config, database handles, loggers,
  clocks and random sources are passed through constructors. Use
  `clock.Clock` and an `io.Reader` for randomness wherever time or
  randomness changes behaviour, so tests are deterministic.
- **Context everywhere.** Every network and database call takes a
  `context.Context`, and no goroutine outlives its context.
- **Errors.** Return wrapped errors (`%w`). Use the sentinels in
  `internal/proto/errors.go` (`ErrInvalid`, `ErrUnauthorized`,
  `ErrForbidden`, `ErrNotFound`, `ErrConflict`, …) for anything callers
  branch on. `httpx.StatusFor` maps them to HTTP status codes and
  `cli.ExitCode` maps them to exit codes. Never panic across a package
  boundary.
- **Secrets** (passwords, tokens, keys, message text) never go into logs,
  error strings, process arguments or the environment. The slog handler
  redacts attributes named `password`, `token`, `key`, `text` and `body`,
  but don't rely on that.
- **Time** is stored as unix milliseconds (`INTEGER`).
- **Schema changes** happen only through a new numbered migration. Never
  edit an applied one.
- **Size.** Keep files under about 300 lines and functions under about 60
  lines. Every exported identifier has a doc comment, and every package has
  a `doc.go` saying what it is for and what it must not import.
- Commits use Conventional Commit prefixes: `feat`, `fix`, `test`, `docs`,
  `build`, `ci`, `refactor`, `chore`.

## Import rules

`internal/archtest` parses every import and fails the build when a rule is
broken:

1. Only `internal/platform/sqlite` imports `modernc.org/sqlite`.
2. `internal/proto` imports nothing internal, and `internal/mcrypto`
   imports only `proto`. `internal/platform/*` imports nothing else
   internal.
3. `internal/server/...` and `internal/client/...` never import each other.
   Only test files, such as `internal/integration`, may use both.
4. A feature package never imports another feature package. The features
   are `server/{account,contacts,messaging,janitor}` and
   `client/{account,contacts,messaging}`.
5. Outside the wiring files (`cmd/*/main.go`, `internal/server/app.go`,
   `internal/cli/app.go`), a file imports at most one feature package.

If your feature needs something from another feature, declare an interface
in the consumer and connect the two in the wiring file. For example,
`client/messaging` declares `Peers`, which `client/contacts` satisfies, and
`cli/app.go` passes one to the other.

## Extension points

| You want to add… | Do this |
|---|---|
| A server feature | New `internal/server/<feature>/` with `Register(r *httpx.Router, svc API)`, called from `internal/server/app.go` |
| A schema change | New `NNNN_<name>.sql` in `internal/server/migrations/` or `internal/client/localdb/migrations/` |
| A message kind | New `Kind…` constant and encoder in `internal/proto/payload.go`, handled in `internal/client/messaging`; old clients show `[unsupported message type]` |
| A CLI command | New file in `internal/cli/commands/` implementing `Command`, appended to `registry()` in `internal/cli/app.go` |
| An API call | One new method in `internal/client/api/endpoints.go` per endpoint |

## How to add a feature

Follow these eight steps in order. Each step names the files that the
existing **contacts** feature (find a user, add a contact, list contacts)
uses, so you can open them next to this guide and copy their shape.

### 1. Write an ADR if it changes the design

If the feature changes the protocol, the threat model or the architecture,
add `docs/adr/NNNN-title.md` with *Context*, *Decision* and *Consequences*.
Contacts needed none, because it fits the existing design. ADR 0004
explains the layout it follows.

### 2. Add a migration

Create the next numbered file. Contacts' table is in
`internal/server/migrations/0001_init.sql`:

```sql
CREATE TABLE contacts (
    user_id    TEXT    NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    contact_id TEXT    NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    added_at   INTEGER NOT NULL,
    PRIMARY KEY (user_id, contact_id),
    CHECK (user_id <> contact_id)
) STRICT, WITHOUT ROWID;
```

A new feature would add `0002_<feature>.sql`. `sqlite.Migrate` applies it
in its own transaction the next time `msgd serve` or `msgd migrate` runs.
Client-side state goes in `internal/client/localdb/migrations/` in the same
way; contacts' pinned keys live in the client's `peers` table.

### 3. Add `proto` types and validation

Wire types, limits and validation live in `internal/proto`, which both
sides import. Contacts uses `proto.PublicUser` and `proto.ContactsResponse`
(`internal/proto/api.go`) and `proto.ValidateUsername`
(`internal/proto/validate.go`). Request types are decoded strictly, so
unknown fields are rejected.

### 4. Add the server store → service → handler, and register the routes

Create `internal/server/<feature>/` with four files. For contacts:

- `doc.go`: what the package does and what it must not import.
- `store.go`: `SQLStore` with methods such as `UserByUsername`, `Add`
  (`INSERT … ON CONFLICT DO NOTHING`, so adding twice is a no-op) and
  `List`. Reads go to `db.R` and writes to `db.W`. Driver errors pass
  through `sqlite.Convert`, and `sql.ErrNoRows` becomes
  `proto.ErrNotFound`.
- `service.go`: declares the `Store` interface it needs and enforces the
  rules (validate the username, refuse to add yourself), taking time from
  an injected `clock.Clock`.
- `handler.go`: declares the `API` interface (the service methods it calls)
  and `Register(r *httpx.Router, svc API)`, which adds the routes:

  ```go
  r.Private("GET /v1/users/{username}", h.find)
  r.Private("GET /v1/contacts", h.list)
  r.Private("PUT /v1/contacts/{username}", h.add)
  ```

  `Public` routes need no token, `Limited` routes are public but
  rate-limited per IP, and `Private` routes require a bearer token. The
  caller is available from `httpx.PrincipalFrom(r.Context())`. Decode bodies
  with `httpx.Decode`, and reply with `httpx.WriteJSON` or
  `httpx.WriteError`.

Then add one line to `internal/server/app.go`:

```go
contacts.Register(rt, contacts.NewService(contacts.NewSQLStore(d.DB), d.Clock))
```

### 5. Add the client API method and client service

- `internal/client/api/endpoints.go`: one method per endpoint, for example
  `User`, `AddContact` and `Contacts`. They map error responses back to the
  `proto` sentinels.
- `internal/client/<feature>/`: a service that declares the `API` and
  `Store` interfaces it needs. `client/contacts/service.go` fetches a user,
  verifies their bundle with `mcrypto.VerifyBundle`, pins it in `localdb`
  and returns a `*MismatchError` if a later fetch differs.

If another client feature needs it, the consumer declares an interface.
`client/messaging` declares `Peers`, and `internal/cli/app.go` passes it
the contacts service.

### 6. Add the CLI command

Add one file per command in `internal/cli/commands/`, for example
`find.go`, `add.go` and `contacts.go`. Each one:

```go
type Find struct{}

func (Find) Name() string    { return "find" }
func (Find) Summary() string { return "Show a user and their key fingerprint" }

func (c Find) Run(ctx context.Context, env *Env, args []string) error {
	fs := flags(env, c.Name(), "find <username>", c.Summary())
	pos, err := parse(fs, args, 1, 1)
	if err != nil {
		return err
	}
	sess, err := env.Open(ctx) // unlocks the keystore, needs a login
	if err != nil {
		return err
	}
	defer sess.Close()
	p, err := sess.Contacts.Find(ctx, pos[0])
	// … print the result to env.Stdout …
}
```

If the command needs a new service, add it to `commands.Session` (with an
interface in `commands/command.go`) and build it in `app.open` in
`internal/cli/app.go`. Then append the command to `registry()` there. It
appears in `msg help` automatically.

### 7. Add tests at every layer

| Layer | Contacts example | How |
|---|---|---|
| server store + service + handler | `internal/server/contacts/contacts_test.go` | temporary SQLite file with migrations; `httptest` against a `Router` |
| client service | `internal/client/contacts/service_test.go` | fake `API` plus a real temporary `localdb`, including key-mismatch cases |
| CLI | `internal/cli/app_test.go` | in-process relay and `cli.Run` with buffers |
| end to end | `internal/integration`, `scripts/e2e.sh` | real binaries or full stacks |

Use table-driven tests, `clock.NewFake` for anything time-based, and run
the tests under `-race`. If you add a feature package, add it to the
`features` list in `internal/archtest/archtest_test.go`.

### 8. Update the documentation

- `docs/PROTOCOL.md`: new endpoints, fields, payload kinds or byte layouts.
- `README.md`: features table, command reference and configuration.
- `CHANGELOG.md`: an entry under `## [Unreleased]`.
- `docs/ROADMAP.md`: remove the item if it was listed there.
- `docs/THREAT_MODEL.md`: if what an attacker can see or do changes.
