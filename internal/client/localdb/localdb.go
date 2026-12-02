package localdb

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"io"

	"github.com/Abhinav-DROID-NG/MSG/internal/mcrypto"
	"github.com/Abhinav-DROID-NG/MSG/internal/platform/sqlite"
	"github.com/Abhinav-DROID-NG/MSG/internal/proto"
)

//go:embed migrations/*.sql
var migrationFiles embed.FS

// FileName is the database file inside the data directory.
const FileName = "msg.db"

// ErrWrongAccount means the database belongs to a different account than
// the keystore.
var ErrWrongAccount = errors.New("localdb: database belongs to a different account")

// DB is an open local database bound to one account and its local key.
type DB struct {
	pair *sqlite.Pair
	key  []byte
	rand io.Reader
}

// Open opens (creating if needed) the database at path, applies migrations
// and checks that it belongs to userID.
func Open(ctx context.Context, path, userID string, localKey []byte, r io.Reader) (*DB, error) {
	if len(localKey) != mcrypto.KeySize {
		return nil, errors.New("localdb: bad local key")
	}
	pair, err := sqlite.Open(ctx, sqlite.Options{Path: path, Readers: 2})
	if err != nil {
		return nil, err
	}
	sub, _ := fsSub(migrationFiles, "migrations")
	if _, err := sqlite.Migrate(ctx, pair, sub); err != nil {
		_ = pair.Close()
		return nil, err
	}
	db := &DB{pair: pair, key: append([]byte(nil), localKey...), rand: r}
	if err := db.bindAccount(ctx, userID); err != nil {
		_ = db.Close()
		return nil, err
	}
	return db, nil
}

// bindAccount records userID in meta on first use and verifies it later.
func (d *DB) bindAccount(ctx context.Context, userID string) error {
	_, err := d.pair.W.ExecContext(ctx,
		`INSERT INTO meta(key, value) VALUES ('user_id', ?) ON CONFLICT(key) DO NOTHING`, userID)
	if err != nil {
		return sqlite.Convert(err)
	}
	var stored string
	if err := d.pair.W.QueryRowContext(ctx, `SELECT value FROM meta WHERE key = 'user_id'`).Scan(&stored); err != nil {
		return sqlite.Convert(err)
	}
	if stored != userID {
		return ErrWrongAccount
	}
	return nil
}

// Close wipes the key and closes the database.
func (d *DB) Close() error {
	mcrypto.Wipe(d.key)
	return d.pair.Close()
}

// Peer is a pinned user.
type Peer struct {
	UserID    string
	Username  string
	Bundle    proto.Bundle
	IsContact bool
	FirstSeen int64
}

const peerCols = `user_id, username, sign_pub, dh_pub, dh_pub_sig, is_contact, first_seen`

func scanPeer(row interface{ Scan(...any) error }) (Peer, error) {
	var p Peer
	err := row.Scan(&p.UserID, &p.Username, &p.Bundle.SignPub, &p.Bundle.DHPub, &p.Bundle.DHPubSig, &p.IsContact, &p.FirstSeen)
	if errors.Is(err, sql.ErrNoRows) {
		return Peer{}, proto.ErrNotFound
	}
	return p, sqlite.Convert(err)
}

// PeerByID returns the pinned peer with that user ID or proto.ErrNotFound.
func (d *DB) PeerByID(ctx context.Context, userID string) (Peer, error) {
	return scanPeer(d.pair.R.QueryRowContext(ctx, `SELECT `+peerCols+` FROM peers WHERE user_id = ?`, userID))
}

// PeerByUsername returns the pinned peer with that username or
// proto.ErrNotFound.
func (d *DB) PeerByUsername(ctx context.Context, username string) (Peer, error) {
	return scanPeer(d.pair.R.QueryRowContext(ctx, `SELECT `+peerCols+` FROM peers WHERE username = ?`, username))
}

// InsertPeer pins a new peer. A peer that is already pinned returns
// proto.ErrConflict.
func (d *DB) InsertPeer(ctx context.Context, p Peer) error {
	_, err := d.pair.W.ExecContext(ctx, `INSERT INTO peers (`+peerCols+`) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		p.UserID, p.Username, p.Bundle.SignPub, p.Bundle.DHPub, p.Bundle.DHPubSig, p.IsContact, p.FirstSeen)
	if sqlite.IsUnique(err) {
		return fmt.Errorf("%w: peer already pinned", proto.ErrConflict)
	}
	return sqlite.Convert(err)
}

// SetContact marks a pinned peer as a contact.
func (d *DB) SetContact(ctx context.Context, userID string) error {
	res, err := d.pair.W.ExecContext(ctx, `UPDATE peers SET is_contact = 1 WHERE user_id = ?`, userID)
	if err != nil {
		return sqlite.Convert(err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return proto.ErrNotFound
	}
	return nil
}

// Contacts returns the peers marked as contacts, ordered by username.
func (d *DB) Contacts(ctx context.Context) ([]Peer, error) {
	rows, err := d.pair.R.QueryContext(ctx, `SELECT `+peerCols+` FROM peers WHERE is_contact = 1 ORDER BY username`)
	if err != nil {
		return nil, sqlite.Convert(err)
	}
	defer rows.Close()
	var out []Peer
	for rows.Next() {
		p, err := scanPeer(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, sqlite.Convert(rows.Err())
}
