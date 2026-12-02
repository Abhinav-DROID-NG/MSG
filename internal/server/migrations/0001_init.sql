-- 0001_init: users, sessions, contacts and the delivery queue.
-- IDs are random 128-bit hex text. Timestamps are unix milliseconds (UTC).

CREATE TABLE users (
    id            TEXT    PRIMARY KEY,
    username      TEXT    NOT NULL UNIQUE COLLATE NOCASE,
    password_hash TEXT    NOT NULL,
    sign_pub      BLOB    NOT NULL,
    dh_pub        BLOB    NOT NULL,
    dh_pub_sig    BLOB    NOT NULL,
    created_at    INTEGER NOT NULL
) STRICT;

CREATE TABLE sessions (
    id           TEXT    PRIMARY KEY,
    token_hash   TEXT    NOT NULL UNIQUE,
    user_id      TEXT    NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    created_at   INTEGER NOT NULL,
    expires_at   INTEGER NOT NULL,
    last_seen_at INTEGER NOT NULL
) STRICT;

CREATE INDEX sessions_user_id ON sessions(user_id);
CREATE INDEX sessions_expires_at ON sessions(expires_at);

CREATE TABLE contacts (
    user_id    TEXT    NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    contact_id TEXT    NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    added_at   INTEGER NOT NULL,
    PRIMARY KEY (user_id, contact_id),
    CHECK (user_id <> contact_id)
) STRICT, WITHOUT ROWID;

CREATE TABLE queue (
    seq          INTEGER PRIMARY KEY AUTOINCREMENT,
    message_id   TEXT    NOT NULL,
    sender_id    TEXT    NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    recipient_id TEXT    NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    envelope     BLOB    NOT NULL,
    queued_at    INTEGER NOT NULL,
    expires_at   INTEGER NOT NULL,
    UNIQUE (message_id, recipient_id)
) STRICT;

CREATE INDEX queue_recipient_seq ON queue(recipient_id, seq);
CREATE INDEX queue_expires_at ON queue(expires_at);
