package messaging

import (
	"context"
	"database/sql"
	"strings"

	"github.com/Abhinav-DROID-NG/MSG/internal/platform/sqlite"
	"github.com/Abhinav-DROID-NG/MSG/internal/proto"
)

// QueueItem is one envelope waiting for its recipient.
type QueueItem struct {
	MessageID   string
	SenderID    string
	RecipientID string
	Envelope    []byte
	QueuedAt    int64
	ExpiresAt   int64
}

// SQLStore implements Store on the relay database.
type SQLStore struct{ db *sqlite.Pair }

// NewSQLStore returns a store using db.
func NewSQLStore(db *sqlite.Pair) *SQLStore { return &SQLStore{db: db} }

// IsContact reports whether contactID is in userID's contacts.
func (s *SQLStore) IsContact(ctx context.Context, userID, contactID string) (bool, error) {
	var one int
	err := s.db.R.QueryRowContext(ctx,
		`SELECT 1 FROM contacts WHERE user_id = ? AND contact_id = ?`, userID, contactID).Scan(&one)
	if err == sql.ErrNoRows {
		return false, nil
	}
	return err == nil, sqlite.Convert(err)
}

// Enqueue stores an envelope. It returns false if the same message ID is
// already queued for the recipient.
func (s *SQLStore) Enqueue(ctx context.Context, it QueueItem) (bool, error) {
	res, err := s.db.W.ExecContext(ctx, `INSERT INTO queue
		(message_id, sender_id, recipient_id, envelope, queued_at, expires_at)
		VALUES (?, ?, ?, ?, ?, ?) ON CONFLICT (message_id, recipient_id) DO NOTHING`,
		it.MessageID, it.SenderID, it.RecipientID, it.Envelope, it.QueuedAt, it.ExpiresAt)
	if err != nil {
		return false, sqlite.Convert(err)
	}
	n, err := res.RowsAffected()
	return n == 1, sqlite.Convert(err)
}

// Pending returns up to limit unexpired envelopes for recipientID, oldest
// first, with each sender's username.
func (s *SQLStore) Pending(ctx context.Context, recipientID string, now int64, limit int) ([]proto.InboxItem, error) {
	rows, err := s.db.R.QueryContext(ctx, `SELECT q.seq, u.username, q.envelope
		FROM queue q JOIN users u ON u.id = q.sender_id
		WHERE q.recipient_id = ? AND q.expires_at > ?
		ORDER BY q.seq LIMIT ?`, recipientID, now, limit)
	if err != nil {
		return nil, sqlite.Convert(err)
	}
	defer rows.Close()
	out := []proto.InboxItem{}
	for rows.Next() {
		var it proto.InboxItem
		var env []byte
		if err := rows.Scan(&it.Seq, &it.FromUsername, &env); err != nil {
			return nil, sqlite.Convert(err)
		}
		it.Envelope = env
		out = append(out, it)
	}
	return out, sqlite.Convert(rows.Err())
}

// Ack deletes the listed messages queued for recipientID and returns how
// many were deleted.
func (s *SQLStore) Ack(ctx context.Context, recipientID string, messageIDs []string) (int, error) {
	if len(messageIDs) == 0 {
		return 0, nil
	}
	args := make([]any, 0, len(messageIDs)+1)
	args = append(args, recipientID)
	for _, id := range messageIDs {
		args = append(args, id)
	}
	q := `DELETE FROM queue WHERE recipient_id = ? AND message_id IN (?` +
		strings.Repeat(",?", len(messageIDs)-1) + `)`
	res, err := s.db.W.ExecContext(ctx, q, args...)
	if err != nil {
		return 0, sqlite.Convert(err)
	}
	n, err := res.RowsAffected()
	return int(n), sqlite.Convert(err)
}
