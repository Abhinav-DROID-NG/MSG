# Changelog

All notable changes to this project are documented here. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/) and the project uses
[Semantic Versioning](https://semver.org/).

## [Unreleased]

## [0.1.0] - 2026-11-30

First release: an end-to-end encrypted CLI messenger with exactly six features — accounts, contacts, messaging, offline delivery, message history and logout.

### Added
- Phase 6: complete README, CONTRIBUTING with the add-a-feature recipe, threat model, operations guide with a systemd unit, roadmap, deviations, coverage gate script and full CI (gates, fuzz smoke, e2e, static release builds, macOS).
- Phase 5: `msg` CLI — command registry with one file per command (`register`, `login`, `find`, `add`, `contacts`, `send`, `read [--follow]`, `chat`, `history`, `logout`, `version`, `help`), global `--home`/`-v` flags, exit codes 0–4, no-echo password prompts, `MSG_PASSWORD_FILE`, sanitized output, and `scripts/e2e.sh`.
- Phase 4: client core — `client/api` (typed /v1 client, HTTPS policy, error mapping), `client/keystore` (keystore file and 8-hour unlock cache), `client/localdb` (pinned peers, sealed history, account binding), `client/account` (register, login, unlock, logout), `client/contacts` (find, add, list, key pinning), `client/messaging` (send, verified receive, history) and the Alice/Bob integration test.
- Phase 3: relay server `msgd` — migration `0001_init`, `httpx` (strict JSON, error mapping, middleware, rate limiting, auth), `account` (register, login with lockout, sessions, logout), `contacts` (find, add, list), `messaging` (send, long-poll inbox, ack), `janitor` (retention), wiring with graceful shutdown, `serve`/`migrate`/`version` subcommands; ADRs 0001, 0003 and 0004.
- Phase 2: `proto` (envelope, payload and API types, limits, validation, IDs, shared errors) and `mcrypto` (signed identities, fingerprints, sealed envelopes, padding, PBKDF2 password hashing, keystore and field sealing) with tamper tests and fuzz targets; `docs/PROTOCOL.md` and ADR 0002.
- Phase 1: `platform/sqlite` (hardened pragmas with read-back, writer/reader pair, `WithTx`, error classification, embedded migrations, 0600 files), `platform/clock` (real and fake), `platform/logging` (slog with redaction) and the `archtest` import-rule test.
- Phase 0: repository bootstrap — Go module, Makefile, CI workflow, docs skeletons, placeholder `msgd` and `msg` binaries.

[Unreleased]: https://github.com/Abhinav-DROID-NG/MSG/compare/v0.1.0...HEAD
[0.1.0]: https://github.com/Abhinav-DROID-NG/MSG/releases/tag/v0.1.0
