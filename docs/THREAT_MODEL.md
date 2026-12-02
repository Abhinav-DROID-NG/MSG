# Threat model

This document states what MSG protects, against whom, and where it stops.
The cryptography is specified in [PROTOCOL.md](PROTOCOL.md).

## Assets

- **Message contents**: the text of every message.
- **Identity keys**: each user's Ed25519 signing key and X25519 key.
- **Session tokens**: bearer tokens for the relay.
- **Passwords**: they unlock the keystore and authenticate to the relay.
- **Metadata**: who talks to whom, when, how often and how much.

## Parties and trust

| Party | Trusted for | Not trusted for |
|---|---|---|
| The user's own machine | Everything (keys are used there) | — |
| The relay (`msgd`) and its operator | Availability; storing queued envelopes; honest key lookups **on first contact** | Message contents, keys, integrity of messages |
| The network | Nothing | Anything (TLS is expected in production) |
| Other users | Their own messages | Anything else |

## What MSG protects

- **Confidentiality of message contents against the relay and the
  network.** Messages are sealed on the sender's machine for the
  recipient's X25519 key, with AES-256-GCM under a key derived through
  HKDF-SHA256. The relay only stores and forwards ciphertext.
- **Integrity and authenticity.** Every envelope is signed with the
  sender's Ed25519 key over all its fields. The recipient verifies the
  signature against the **pinned** key before it derives any decryption
  key, and checks that the envelope is addressed to it. A relay that
  tampers with, reorders fields of, or redirects an envelope is detected,
  and the envelope is dropped with a warning.
- **Key substitution after first contact.** Public keys are pinned the
  first time a client sees them. Keys never rotate (accounts are
  single-device), so a different key for a known user can only come from a
  misbehaving relay. The client refuses to use it and shows both
  fingerprints.
- **Replays and duplicates.** Message IDs are unique per recipient on the
  relay and per local database, so a replayed envelope is stored once.
- **Secrets at rest on the client.** Keys and the session token are in
  `keystore.json` (mode 0600), sealed with AES-256-GCM under a key derived
  from the password with PBKDF2-HMAC-SHA256 (600,000 iterations). Message
  contents in `msg.db` are sealed under a random local key, with the
  message ID in the associated data so ciphertext cannot be moved between
  rows.
- **Secrets at rest on the relay.** Passwords are stored only as PBKDF2
  hashes, and session tokens only as SHA-256 hashes, so a database leak
  does not reveal usable tokens.
- **Online password guessing.** Login is throttled per IP (token bucket),
  and each username is locked for one minute after five failures. Unknown
  usernames are checked against a dummy hash, so the timing does not reveal
  whether an account exists.
- **Terminal injection.** Incoming text is shown with control and
  bidirectional-override characters replaced.
- **Logs.** The relay's access log records method, route, status, duration
  and user ID only. It never records bodies, tokens or passwords.

## Known limitations

These are deliberate trade-offs, not bugs.

1. **No forward secrecy.** Each envelope's key includes a static-static
   X25519 term, and the recipient's long-term key is needed to open it.
   Anyone who obtains a user's identity key (for example, by stealing
   `keystore.json` and the password, or the unlock cache while it is valid)
   can decrypt every recorded envelope ever sent to that user.
   See [ADR 0002](adr/0002-per-message-envelope-encryption.md).
2. **The relay sees metadata.** It knows every account's username, who
   adds whom as a contact, who sends to whom and when, IP addresses, and
   approximate message sizes. Padding to 256-byte buckets only reduces the
   size signal.
3. **No in-app key verification.** `msg find`, `msg add` and
   `msg contacts` show fingerprints, but there is no command to mark a key
   as verified. A relay that lies about a user's keys **at first contact**
   is not detected unless the users compare fingerprints over another
   channel.
4. **One device per account.** The keystore exists only on the machine
   where you registered. If you lose it, you lose the identity and its
   history; there is no recovery.
5. **PBKDF2, not Argon2id.** Argon2id is not in the Go standard library.
   PBKDF2 with 600,000 iterations is much weaker against GPU attacks on a
   stolen keystore or relay database. Online guessing is throttled; offline
   guessing is not. Use a long password.
6. **Local metadata is not encrypted.** `msg.db` stores the peer, direction
   and timestamps of each message in the clear, and the keystore's profile
   (username, user ID, server URL) is also in the clear. Use full-disk
   encryption.
7. **No deniability.** Ed25519 signatures let the recipient prove to a
   third party that the sender wrote a message.
8. **Unlock cache.** After `register`, `login` or a password prompt, the
   derived keystore key is cached for 8 hours in a 0600 file under
   `$XDG_RUNTIME_DIR/msg/` (usually a tmpfs that only you can read).
   During that time, anyone who can read your files can unlock the
   keystore. `msg logout` deletes the cache.
9. **The relay can deny service.** It can drop, delay or withhold
   messages, refuse logins, or delete accounts. MSG does not detect a relay
   that silently drops messages.
10. **Transport.** Clients refuse plain HTTP except to loopback addresses
    unless `--insecure` is given. If you deploy without TLS, tokens and
    metadata are exposed on the network (message contents stay
    encrypted).
11. **Unaudited software.** MSG has not been reviewed by a third party. Do
    not use it for high-risk communication.

## Out of scope

- A compromised client machine (malware, keyloggers, a root attacker).
- Side channels on the client machine (timing, memory remanence). MSG
  zeroes key buffers on a best-effort basis, but Go's runtime may keep
  copies.
- Traffic analysis by a global network observer.
- Physical access to an unlocked machine.
