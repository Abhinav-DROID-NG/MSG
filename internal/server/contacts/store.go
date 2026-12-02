package contacts

import (
	"context"
	"database/sql"
	"errors"

	"github.com/Abhinav-DROID-NG/MSG/internal/platform/sqlite"
	"github.com/Abhinav-DROID-NG/MSG/internal/proto"
)

// SQLStore implements Store on the relay database.
type SQLStore struct{ db *sqlite.Pair }

// NewSQLStore returns a store using db.
func NewSQLStore(db *sqlite.Pair) *SQLStore { return &SQLStore{db: db} }

// UserByUsername returns a user's public record or proto.ErrNotFound.
func (s *SQLStore) UserByUsername(ctx context.Context, username string) (proto.PublicUser, error) {
	var u proto.PublicUser
	err := s.db.R.QueryRowContext(ctx, `SELECT id, username, sign_pub, dh_pub, dh_pub_sig
		FROM users WHERE username = ?`, username).
		Scan(&u.ID, &u.Username, &u.Bundle.SignPub, &u.Bundle.DHPub, &u.Bundle.DHPubSig)
	if errors.Is(err, sql.ErrNoRows) {
		return proto.PublicUser{}, proto.ErrNotFound
	}
	return u, sqlite.Convert(err)
}

// Add records contactID as a contact of userID. Adding twice is a no-op.
func (s *SQLStore) Add(ctx context.Context, userID, contactID string, now int64) error {
	_, err := s.db.W.ExecContext(ctx, `INSERT INTO contacts (user_id, contact_id, added_at)
		VALUES (?, ?, ?) ON CONFLICT (user_id, contact_id) DO NOTHING`, userID, contactID, now)
	return sqlite.Convert(err)
}

// List returns userID's contacts ordered by username.
func (s *SQLStore) List(ctx context.Context, userID string) ([]proto.PublicUser, error) {
	rows, err := s.db.R.QueryContext(ctx, `SELECT u.id, u.username, u.sign_pub, u.dh_pub, u.dh_pub_sig
		FROM contacts c JOIN users u ON u.id = c.contact_id
		WHERE c.user_id = ? ORDER BY u.username`, userID)
	if err != nil {
		return nil, sqlite.Convert(err)
	}
	defer rows.Close()
	out := []proto.PublicUser{}
	for rows.Next() {
		var u proto.PublicUser
		if err := rows.Scan(&u.ID, &u.Username, &u.Bundle.SignPub, &u.Bundle.DHPub, &u.Bundle.DHPubSig); err != nil {
			return nil, sqlite.Convert(err)
		}
		out = append(out, u)
	}
	return out, sqlite.Convert(rows.Err())
}
