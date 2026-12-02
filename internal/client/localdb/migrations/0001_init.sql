-- 0001_init: the client's local database.
-- messages.content is AES-256-GCM sealed under the keystore's local_key with
-- AAD "messages.content" || id. Other columns are stored in the clear.

CREATE TABLE meta (
    key   TEXT PRIMARY KEY,
    value TEXT NOT NULL
) STRICT;

CREATE TABLE peers (
    user_id    TEXT    PRIMARY KEY,
    username   TEXT    NOT NULL COLLATE NOCASE,
    sign_pub   BLOB    NOT NULL,
    dh_pub     BLOB    NOT NULL,
    dh_pub_sig BLOB    NOT NULL,
    is_contact INTEGER NOT NULL DEFAULT 0 CHECK (is_contact IN (0, 1)),
    first_seen INTEGER NOT NULL
) STRICT;

CREATE INDEX peers_username ON peers(username);

CREATE TABLE messages (
    seq         INTEGER PRIMARY KEY AUTOINCREMENT,
    id          TEXT    NOT NULL UNIQUE,
    peer_id     TEXT    NOT NULL REFERENCES peers(user_id),
    direction   TEXT    NOT NULL CHECK (direction IN ('in', 'out')),
    content     BLOB    NOT NULL,
    sent_at     INTEGER NOT NULL,
    received_at INTEGER NOT NULL
) STRICT;

CREATE INDEX messages_peer_seq ON messages(peer_id, seq);
