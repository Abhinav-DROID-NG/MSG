# ADR 0002: Per-message envelope encryption without forward secrecy

Status: accepted

## Context

MSG needs end-to-end encryption between two single-device accounts, using only
the Go standard library. A ratcheting protocol (Signal's Double Ratchet or
MLS) gives forward secrecy and post-compromise security, but needs per-session
state on both ends, careful handling of out-of-order and lost messages,
prekey management on the server, and a lot of code that is easy to get wrong.
The relay must also deliver messages to recipients who are offline for days.

## Decision

Each message is sealed independently (see `docs/PROTOCOL.md` §5):

- a fresh ephemeral X25519 key per message, combined with a static-static
  X25519 term (`s1 || s2`) through HKDF-SHA256, so the key depends on both the
  sender's and the recipient's long-term keys;
- AES-256-GCM over a padded payload, with the header fields bound into the
  associated data;
- an Ed25519 signature by the sender over every envelope field, verified
  against the sender's pinned key before any key derivation.

No session state is kept between messages.

## Consequences

- **No forward secrecy.** Anyone who obtains a recipient's X25519 private key
  can decrypt every past envelope addressed to them, if they recorded it.
- **No deniability.** Signatures make authorship provable to the recipient.
- Messages are independent: loss, reordering and duplication need no recovery
  logic, and offline delivery is trivial.
- The design is small enough to review in one sitting and is covered by
  tamper and fuzz tests.
- A ratchet can be added later as a new envelope version (`"v":2`) without
  touching the relay, which treats envelopes as opaque.
