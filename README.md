# MSG

MSG is a small, end-to-end encrypted messenger for the terminal. It has two
binaries built from one Go module:

- **`msgd`**, the relay server. It stores and forwards ciphertext only, and
  never sees keys or plaintext.
- **`msg`**, the client CLI.

MSG is written in Go using the standard library plus one dependency, the
pure-Go SQLite driver `modernc.org/sqlite`. Both binaries are static and are
built with `CGO_ENABLED=0`.

## Features

MSG does six things:

| # | Feature | What it does |
|---|---|---|
| 1 | Accounts | Register and log in (`msg register`, `msg login`) |
| 2 | Contacts | Find and add another user (`msg find`, `msg add`, `msg contacts`) |
| 3 | Messaging | Send and receive end-to-end encrypted text (`msg send`, `msg read`, `msg chat`) |
| 4 | Offline delivery | The relay keeps messages until the recipient fetches them (30 days at most) |
| 5 | Message history | Every message is kept in an encrypted local database (`msg history`) |
| 6 | Logout | End the session (`msg logout`) |

Everything else (groups, attachments, receipts, multi-device and more) is out
of scope for now; see [docs/ROADMAP.md](docs/ROADMAP.md).

## Quickstart

You need Go 1.26 or newer. Clone the repository and run `make build`, which
produces `bin/msgd` and `bin/msg`. Then these five commands start a relay
and send a first message:

```sh
./bin/msgd serve &                               # relay on 127.0.0.1:8080, database ./msgd.db
./bin/msg --home /tmp/alice register alice       # asks for a password twice
./bin/msg --home /tmp/bob register bob
./bin/msg --home /tmp/alice add bob
./bin/msg --home /tmp/alice send bob "hello bob"
```

Bob reads it with `./bin/msg --home /tmp/bob read`, which prints
`<date> <time> alice: hello bob`.

`--home` gives each user their own data directory, so you can try both
sides on one machine. Normally you leave it out (see *Configuration*).

## How it works

1. `msg register` creates an Ed25519 signing key and a signed X25519 key,
   stores them in a password-encrypted keystore, and uploads only the
   public keys.
2. `msg add bob` fetches Bob's public keys, checks their signature and
   **pins** them. If the server later returns different keys for Bob, MSG
   refuses to use them and shows both fingerprints.
3. `msg send` seals each message for the recipient (ephemeral and static
   X25519, HKDF-SHA256, AES-256-GCM, padded to 256-byte buckets) and signs
   the whole envelope with Ed25519.
4. The relay queues the envelope. The recipient's client long-polls
   `/v1/inbox`, verifies and decrypts the envelope, stores it in its
   encrypted local database and acknowledges it, and the relay then deletes
   it.

The byte-level protocol is in [docs/PROTOCOL.md](docs/PROTOCOL.md) and the
security properties are in [docs/THREAT_MODEL.md](docs/THREAT_MODEL.md).

## Architecture

```
cmd/msgd, cmd/msg          wiring only
internal/proto             wire types, limits, validation (imports nothing internal)
internal/mcrypto           all cryptography (imports only proto)
internal/platform          sqlite wrapper, clock, logging
internal/server/...        relay: httpx + feature packages account, contacts, messaging, janitor
internal/client/...        client: api, keystore, localdb + features account, contacts, messaging
internal/cli/...           msg commands (one file each) and their wiring
```

Code is grouped by feature, and each feature runs handler → service → store.
Features never import each other, and `internal/archtest` enforces the import
rules. To add a feature, follow the recipe in
[CONTRIBUTING.md](CONTRIBUTING.md). Design decisions are recorded in
[docs/adr](docs/adr).

## Command reference

| Command | What it does |
|---|---|
| `msg register [--server URL] [--insecure] <username>` | Create an account and log in (default server `http://127.0.0.1:8080`) |
| `msg login [--server URL] [--insecure] <username>` | Log in with the existing keystore |
| `msg find <username>` | Show a user and their key fingerprint |
| `msg add <username>` | Add a contact |
| `msg contacts` | List contacts with fingerprints |
| `msg send <username> <text>` | Send one message; use `-` as the text to read it from stdin |
| `msg read [--follow]` | Fetch and print new messages; `--follow` keeps waiting |
| `msg chat <username>` | Show the last 20 messages, then send each line you type; `/quit` or Ctrl-D leaves |
| `msg history <username> [-n 50]` | Show past messages, oldest first |
| `msg logout` | Revoke the session and forget the cached unlock key |
| `msg version`, `msg help [command]` | Build information and help |

Global flags: `--home DIR` (data directory) and `-v` (verbose). Exit codes:
`0` success, `1` error, `2` usage, `3` not logged in or keystore locked,
`4` server unreachable.

## Configuration

**Client**

| Setting | Meaning |
|---|---|
| `--home`, `$MSG_HOME` | Data directory (mode 0700) holding `keystore.json` and `msg.db`. Default `$XDG_DATA_HOME/msg`, else `~/.local/share/msg` |
| `$XDG_RUNTIME_DIR` | Where the unlock key is cached for 8 hours (`$XDG_RUNTIME_DIR/msg/`; fallback: a 0700 directory in the OS temp dir) |
| `$MSG_PASSWORD_FILE` | File whose first line is the password, for non-interactive use. Passwords are never accepted as arguments or plain environment variables |
| `$NO_COLOR` | Disable colored output |

The client requires HTTPS unless the server is on a loopback address or you
pass `--insecure` to `register`/`login`.

**Server** (`msgd serve`; every flag has an environment fallback)

| Flag | Environment | Default | Meaning |
|---|---|---|---|
| `-listen` | `MSGD_LISTEN` | `127.0.0.1:8080` | Listen address |
| `-db` | `MSGD_DB` | `msgd.db` | SQLite database path |
| `-tls-cert`, `-tls-key` | `MSGD_TLS_CERT`, `MSGD_TLS_KEY` | (none) | Serve HTTPS directly (TLS 1.2+) |
| `-session-ttl` | `MSGD_SESSION_TTL` | `720h` | Session token lifetime |
| `-log-level` | `MSGD_LOG_LEVEL` | `info` | `debug`, `info`, `warn`, `error` |
| `-log-format` | `MSGD_LOG_FORMAT` | `text` | `text` or `json` |
| `-trusted-proxy-header` | `MSGD_TRUSTED_PROXY_HEADER` | (none) | Client-IP header set by your reverse proxy, e.g. `X-Forwarded-For` |

## Running the relay

```sh
msgd migrate -db /var/lib/msgd/msgd.db   # optional: serve also applies migrations
msgd serve -db /var/lib/msgd/msgd.db -listen 127.0.0.1:8080
```

`msgd` shuts down gracefully on SIGINT or SIGTERM. It wakes waiting
long-polls, lets in-flight requests finish within 20 seconds, and
checkpoints the database. To run it as a systemd service behind a TLS
reverse proxy, and for backups, upgrades and retention, see
[docs/OPERATIONS.md](docs/OPERATIONS.md).

## Development

Prerequisites: Go 1.26+, plus `gcc` for `make race` only, because the race
detector needs cgo. The binaries never do.

```sh
make fmt vet test   # formatting, vet, tests with CGO_ENABLED=0
make race           # tests under the race detector
make cover          # coverage gate (total >= 75%, mcrypto and platform/sqlite >= 90%)
make fuzz           # each fuzz target for 60s
make e2e            # builds both binaries and drives them end to end
make release        # static binaries for linux/darwin x amd64/arm64 in dist/
```

## Known limitations

These are explained in [docs/THREAT_MODEL.md](docs/THREAT_MODEL.md).

- **No forward secrecy.** Someone who steals an identity key can decrypt past
  messages addressed to it.
- **The server sees metadata:** who talks to whom, when, and approximate
  message sizes.
- **No in-app key verification.** Fingerprints are shown and pinned on first
  use, but a server that lies at first contact is not detected unless you
  compare fingerprints out of band.
- **One device per account.** If you lose the keystore, you lose the
  identity and its history.
- **PBKDF2 (600,000 iterations), not Argon2id,** because only the former is
  in the Go standard library.
- **Local metadata is not encrypted** (who, when, direction). Use full-disk
  encryption.
- **No deniability.** Signatures prove authorship to the recipient.
- **Unaudited software.** Do not use it for high-risk communication.

Deviations from the original build specification are listed in
[docs/DEVIATIONS.md](docs/DEVIATIONS.md).

## License

MIT. See [LICENSE](LICENSE).
