# Roadmap

Version 0.1.0 does six things: accounts, contacts, messaging, offline
delivery, message history and logout. Everything below was deliberately
left out. Each item names the extension point it would use (see
`CONTRIBUTING.md`, *Extension points*). Nothing here exists in the code, not
even as a stub.

| Candidate feature | Extension point it would use |
|---|---|
| Groups | Server feature `internal/server/groups` + migration (`groups`, `group_members`); new payload kind with fan-out per member in `client/messaging`; CLI commands `group-*` |
| Attachments and images | New payload kind (`"k":"file"`) referencing an encrypted blob; server feature `blobs` + migration; API client methods for upload and download |
| Delivery receipts | New payload kind (`"k":"receipt"`) sent on ack; handled in `client/messaging` |
| Read receipts | New payload kind (`"k":"read"`); a local migration adding a `read_at` column |
| Replies | New field in the `text` payload (unknown fields are ignored by older clients) or a new kind; local migration |
| Disappearing messages | New payload field with a TTL; client janitor and local migration |
| Search | Client-only: a local migration adding an index over decrypted text (needs a design for encrypted search); CLI command `search` |
| Export | Client-only CLI command `export` reading `localdb` |
| Editing messages | New payload kind (`"k":"edit"`) referencing a message ID; local migration |
| Deleting messages | New payload kind (`"k":"delete"`); local deletion in `localdb` |
| Removing contacts | Server: new route `DELETE /v1/contacts/{username}` in `server/contacts`; API client method; CLI command |
| Password change | Server: new route in `server/account`; client re-seals the keystore with a new KDF key; CLI command |
| Session listing | Server: new route listing `sessions` in `server/account`; CLI command |
| Account deletion | Server: new route in `server/account` (cascading deletes already in the schema); CLI command |
| Multi-device | New ADR; server feature for device keys + migration; envelope version 2 with one ciphertext per device |
| Safety-number verification | Client: local migration adding a `verified` flag to `peers`; CLI command `verify`; a `trust` command to re-pin changed keys |
| Typing indicators | Ephemeral payload kind not stored in history; would need a push channel (see ADR 0003) |
| Presence | Server feature recording last activity; new route; privacy review required |
| Push notifications | New server feature integrating a push service; new ADR (metadata exposure) |
| Full-screen TUI | New CLI front end built on the same `commands.Env` services |
| Docker or container images | Build tooling only (`Dockerfile`, CI job); no code changes |
| Metrics endpoint | `server/httpx` middleware + a new public route registered in `server/app.go` |
| Forward secrecy | Envelope version 2 with a ratchet; new ADR superseding ADR 0002 |
| Argon2id password hashing | Hasher implementation behind `mcrypto.Hasher`; the rehash-on-login path already exists |
