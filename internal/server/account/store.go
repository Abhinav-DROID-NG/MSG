package account

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/Abhinav-DROID-NG/MSG/internal/platform/sqlite"
	"github.com/Abhinav-DROID-NG/MSG/internal/proto"
)

// User is a stored account.
type User struct {
	ID           string
	Username     string
	PasswordHash string
	Bundle       proto.Bundle
	CreatedAt    int64
}

// Session is a stored session. TokenHash is the hex SHA-256 of the token.
type Session struct {
	ID         string
	TokenHash  string
	UserID     string
	CreatedAt  int64
	ExpiresAt  int64
	LastSeenAt int64
}

// SQLStore implements Store on the relay database.
type SQLStore struct{ db *sqlite.Pair }

// NewSQLStore returns a store using db.
func NewSQLStore(db *sqlite.Pair) *SQLStore { return &SQLStore{db: db} }

// CreateUser inserts u and its first session in one transaction. A taken
// username returns proto.ErrConflict.
func (s *SQLStore) CreateUser(ctx context.Context, u User, sess Session) error {
	err := sqlite.WithTx(ctx, s.db.W, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO users
			(id, username, password_hash, sign_pub, dh_pub, dh_pub_sig, created_at)
			VALUES (?, ?, ?, ?, ?, ?, ?)`,
			u.ID, u.Username, u.PasswordHash, u.Bundle.SignPub, u.Bundle.DHPub, u.Bundle.DHPubSig, u.CreatedAt)
		if err != nil {
			return err
		}
		return insertSession(ctx, tx, sess)
	})
	if sqlite.IsUnique(err) {
		return fmt.Errorf("%w: username is taken", proto.ErrConflict)
	}
	return err
}

// UserByUsername returns the user with that username (case-insensitive) or
// proto.ErrNotFound.
func (s *SQLStore) UserByUsername(ctx context.Context, username string) (User, error) {
	var u User
	err := s.db.R.QueryRowContext(ctx, `SELECT id, username, password_hash, sign_pub, dh_pub, dh_pub_sig, created_at
		FROM users WHERE username = ?`, username).
		Scan(&u.ID, &u.Username, &u.PasswordHash, &u.Bundle.SignPub, &u.Bundle.DHPub, &u.Bundle.DHPubSig, &u.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, proto.ErrNotFound
	}
	return u, sqlite.Convert(err)
}

// SetPasswordHash replaces a user's password hash.
func (s *SQLStore) SetPasswordHash(ctx context.Context, userID, hash string) error {
	_, err := s.db.W.ExecContext(ctx, `UPDATE users SET password_hash = ? WHERE id = ?`, hash, userID)
	return sqlite.Convert(err)
}

// CreateSession inserts a session.
func (s *SQLStore) CreateSession(ctx context.Context, sess Session) error {
	return sqlite.WithTx(ctx, s.db.W, func(tx *sql.Tx) error { return insertSession(ctx, tx, sess) })
}

func insertSession(ctx context.Context, tx *sql.Tx, sess Session) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO sessions
		(id, token_hash, user_id, created_at, expires_at, last_seen_at) VALUES (?, ?, ?, ?, ?, ?)`,
		sess.ID, sess.TokenHash, sess.UserID, sess.CreatedAt, sess.ExpiresAt, sess.LastSeenAt)
	return err
}

// SessionByTokenHash returns the session with that token hash or
// proto.ErrNotFound.
func (s *SQLStore) SessionByTokenHash(ctx context.Context, tokenHash string) (Session, error) {
	var sess Session
	err := s.db.R.QueryRowContext(ctx, `SELECT id, token_hash, user_id, created_at, expires_at, last_seen_at
		FROM sessions WHERE token_hash = ?`, tokenHash).
		Scan(&sess.ID, &sess.TokenHash, &sess.UserID, &sess.CreatedAt, &sess.ExpiresAt, &sess.LastSeenAt)
	if errors.Is(err, sql.ErrNoRows) {
		return Session{}, proto.ErrNotFound
	}
	return sess, sqlite.Convert(err)
}

// TouchSession records activity on a session.
func (s *SQLStore) TouchSession(ctx context.Context, id string, now int64) error {
	_, err := s.db.W.ExecContext(ctx, `UPDATE sessions SET last_seen_at = ? WHERE id = ?`, now, id)
	return sqlite.Convert(err)
}

// DeleteSession removes a session. Deleting a missing session is not an
// error.
func (s *SQLStore) DeleteSession(ctx context.Context, id string) error {
	_, err := s.db.W.ExecContext(ctx, `DELETE FROM sessions WHERE id = ?`, id)
	return sqlite.Convert(err)
}
