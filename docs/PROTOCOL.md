# MSG protocol, version 1

This document is the normative description of MSG's wire format and
cryptography. Code lives in `internal/proto` (types, limits, validation) and
`internal/mcrypto` (cryptography). All randomness comes from `crypto/rand`.

Notation: `||` is byte concatenation. `u32be(n)` and `u64be(n)` are big-endian
unsigned integers. Strings are UTF-8 bytes without a terminator. "base64" means
standard base64 with padding (Go's `encoding/json` encoding of `[]byte`).

## 1. Identifiers and time

- **IDs** (users, sessions, messages) are 16 random bytes encoded as 32
  lowercase hex characters.
- **Timestamps** are unix milliseconds (UTC) everywhere: in envelopes, in the
  API and in both databases.
- **Usernames** are lowercased and trimmed, then must match
  `^[a-z][a-z0-9_]{2,31}$`. Lookups are case-insensitive.
- **Passwords** are 10–128 bytes and must not equal the username.

## 2. Length-prefixed encoding (LP)

```
LP(f1, f2, ..., fn) = u32be(len f1) || f1 || u32be(len f2) || f2 || ... || u32be(len fn) || fn
```

Every byte string that is signed or used as AEAD associated data is built with
`LP`, so field boundaries cannot be shifted. A timestamp field is `u64be(ts)`.

## 3. Identity keys and bundle

Each account has:

- an Ed25519 signing key pair (`sign_priv`, `sign_pub`, 32-byte seed);
- an X25519 key pair (`dh_priv`, `dh_pub`).

The X25519 public key is signed:

```
dh_pub_sig = Ed25519.Sign(sign_priv, "msg-dhkey-v1" || dh_pub)
```

The **public bundle** is `{sign_pub (32), dh_pub (32), dh_pub_sig (64)}`, sent
as base64 JSON fields. A bundle with a wrong length or a bad signature is
rejected by both the server (at registration) and clients (on every fetch).

**Fingerprint:**

```
fp = SHA-256("msg-fp-v1" || sign_pub || dh_pub)[0:16]
```

shown as 32 hex digits in 8 groups of 4, for example
`3f2a 9c01 77de 0b4e 51aa c3d2 8e90 1f6b`.

**Key pinning.** A client stores (pins) a user's bundle the first time it
fetches it. Keys never rotate and accounts are single-device, so a later
bundle that differs from the pinned one can only come from a misbehaving
server. The client then refuses to send to or accept messages from that user
and prints both fingerprints.

## 4. Padding

```
pad(p) = u32be(len p) || p || zeros
```

The total length is rounded up to the next multiple of 256 bytes (a minimum of
256). Unpadding rejects input whose length is not a positive multiple of 256,
whose declared length does not fit, whose padding bytes are not all zero, or
whose padding is a whole block or longer (each payload has exactly one
encoding).

## 5. Sealed envelope

Sender `S` (user ID `from`, keys `S.sign_priv`, `S.dh`) sends payload `p` to
recipient `R` (user ID `to`, pinned bundle `R.dh_pub`). `mid` is a fresh
random 128-bit hex ID and `ts` the sender's clock in unix milliseconds.

1. Generate an ephemeral X25519 key pair `e`, `e_pub`.
2. `s1 = X25519(e, R.dh_pub)`, `s2 = X25519(S.dh_priv, R.dh_pub)`.
3. ```
   key = HKDF-SHA256(ikm  = s1 || s2,
                     salt = e_pub || R.dh_pub,
                     info = "msg/v1/msg" || S.dh_pub,
                     len  = 32)
   ```
4. `nonce` = 12 random bytes.
   ```
   aad = LP("msg-aad-v1", mid, from, to, u64be(ts), e_pub)
   ct  = AES-256-GCM-Seal(key, nonce, pad(p), aad)      // includes the 16-byte tag
   ```
5. ```
   sig = Ed25519.Sign(S.sign_priv,
           LP("msg-envelope-v1", mid, from, to, u64be(ts), e_pub, nonce, ct))
   ```

**Envelope JSON:**

```json
{"v":1,"mid":"<hex>","from":"<user id>","to":"<user id>","ts":1767225600000,
 "epk":"<base64 32>","n":"<base64 12>","ct":"<base64>","sig":"<base64 64>"}
```

Structural rules (checked by both relay and clients): `v` is 1; `mid`, `from`
and `to` are valid IDs and `from != to`; `ts > 0`; `epk` is 32 bytes, `n` 12
bytes, `sig` 64 bytes; `len(ct) - 16` is a positive multiple of 256. Unknown
JSON fields are rejected. The relay accepts envelopes up to 64 KiB of JSON.

**Opening.** The recipient:

1. validates the structure and checks `from` equals the expected sender's ID;
2. verifies `sig` against the sender's **pinned** `sign_pub` before deriving
   any key;
3. checks `to` equals its own user ID;
4. computes `s1 = X25519(R.dh_priv, e_pub)`, `s2 = X25519(R.dh_priv, S.dh_pub)`,
   derives `key` as above, decrypts and unpads.

Any failure yields one generic error. There is no forward secrecy: the static
`s2` term and the recipient's static key mean that whoever steals `R.dh_priv`
can decrypt every envelope ever addressed to `R` (see ADR 0002).

## 6. Payload

The plaintext inside an envelope is JSON:

```json
{"k":"text","t":"hello"}
```

- `k` (kind) is required. Version 1 defines only `text`.
- For `text`, `t` is 1 to 8192 bytes of valid UTF-8.
- The encoded payload must be at most 40 KiB before padding.
- Clients ignore unknown fields and display an unknown kind as
  `[unsupported message type]`, so new kinds can be introduced without
  breaking older clients.

## 7. Passwords and sessions (server)

**Password hash:** PBKDF2-HMAC-SHA256, 600,000 iterations, 16-byte random
salt, 32-byte output, stored as

```
$pbkdf2-sha256$i=600000$<salt, unpadded std base64>$<hash, unpadded std base64>
```

Verification is constant time. If a correct password was hashed with fewer
iterations than the server's current setting, the server rehashes it at login.
Unknown usernames are verified against a dummy hash so timing does not reveal
whether an account exists.

**Session token:** `mst_` followed by 32 random bytes in unpadded base64url.
The server stores only `SHA-256(token)` (hex). Tokens expire after 30 days by
default and are sent as `Authorization: Bearer <token>`.

## 8. Client keystore

`keystore.json` (mode 0600):

```json
{
  "v": 1,
  "kdf": {"alg": "pbkdf2-sha256", "iter": 600000, "salt": "<base64 16>"},
  "sealed": "<base64 nonce(12) || AES-256-GCM ciphertext>",
  "profile": {"username": "alice", "user_id": "<hex>", "server_url": "https://..."}
}
```

- `kdf_key = PBKDF2-HMAC-SHA256(password, salt, iter, 32)`.
- `sealed = nonce || AES-256-GCM(kdf_key, nonce, secrets_json, aad = "msg-keystore-v1")`.
- `secrets_json = {"sign_seed","dh_priv","local_key","token"}` (base64 bytes
  and the session token string).
- `profile` is not secret and stays in the clear.

The derived `kdf_key` (not the password) is cached for 8 hours in
`$XDG_RUNTIME_DIR/msg/` (see `docs/DEVIATIONS.md` for the file name) with
file mode 0600 inside a 0700 directory.

## 9. Local field sealing

`messages.content` in the client database is
`nonce(12) || AES-256-GCM(local_key, nonce, payload_json, aad = "messages.content" || message_id)`.
Binding the row's message ID into the AAD stops ciphertext being moved between
rows. Other columns (peer, direction, timestamps) are not encrypted.

## 10. HTTP API

All endpoints are JSON under `/v1`. Request bodies are decoded strictly
(unknown fields rejected, one JSON value only). Authenticated endpoints need
`Authorization: Bearer <token>`.

| Method and path | Auth | Request | Success response |
|---|---|---|---|
| `POST /v1/register` | public | `{"username","password","bundle":{"sign_pub","dh_pub","dh_pub_sig"}}` | `201 {"token","expires_at","user":{"id","username"}}` |
| `POST /v1/login` | public | `{"username","password"}` | `200 {"token","expires_at","user":{...}}` |
| `GET /v1/users/{username}` | bearer | — | `200 {"id","username","bundle":{...}}` |
| `GET /v1/contacts` | bearer | — | `200 {"contacts":[{"id","username","bundle"}]}` |
| `PUT /v1/contacts/{username}` | bearer | — | `200 {"id","username","bundle"}` (idempotent) |
| `POST /v1/messages` | bearer | envelope JSON (≤ 64 KiB) | `202 {"result":"queued"}` or `200 {"result":"duplicate"}` |
| `GET /v1/inbox?wait=25&limit=100` | bearer | — | `200 {"messages":[{"seq","from_username","envelope":{...}}]}` |
| `POST /v1/inbox/ack` | bearer | `{"message_ids":["<mid>",...]}` (≤ 100) | `200 {"acked":n}` |
| `POST /v1/logout` | bearer | — | `204` |
| `GET /healthz` | public | — | `200 {"status":"ok"}` |

**Rules.**

- `POST /v1/messages`: `from` must be the authenticated user and the
  recipient must be in the sender's contacts (otherwise `403 forbidden`).
  Resending a `mid` already queued for that recipient returns `duplicate`
  and never stores a second copy.
- `GET /v1/inbox` returns pending envelopes oldest first. If none are pending
  it waits up to `wait` seconds (default 25, maximum 30) for a new one and
  then returns an empty list. `limit` defaults to and is capped at 100.
- Acknowledged envelopes are deleted. Unacknowledged envelopes expire 30 days
  after they were queued.
- Login failures are not distinguishable between unknown user and wrong
  password. After 5 failures a username is locked for one minute
  (`429 rate_limited`). Register and login are also rate limited per client
  IP; a `429` carries `Retry-After` in seconds.

**Errors** have the form `{"error":{"code":"...","message":"..."}}`:

| Code | HTTP status |
|---|---|
| `bad_request` | 400 |
| `unauthorized` | 401 |
| `forbidden` | 403 |
| `not_found` | 404 |
| `conflict` | 409 |
| `too_large` | 413 |
| `rate_limited` | 429 |
| `internal` | 500 |
