package localdb

import (
	"context"
	"io/fs"

	"github.com/Abhinav-DROID-NG/MSG/internal/mcrypto"
	"github.com/Abhinav-DROID-NG/MSG/internal/platform/sqlite"
)

// Message directions.
const (
	DirIn  = "in"
	DirOut = "out"
)

// Message is one stored message. Payload is the decrypted payload JSON.
type Message struct {
	ID         string
	PeerID     string
	Direction  string
	Payload    []byte
	SentAt     int64
	ReceivedAt int64
}

func contentAAD(id string) []byte { return append([]byte("messages.content"), id...) }

// InsertMessage seals the payload and stores the message. It returns false
// if a message with the same ID is already stored.
func (d *DB) InsertMessage(ctx context.Context, m Message) (bool, error) {
	sealed, err := mcrypto.SealField(d.rand, d.key, contentAAD(m.ID), m.Payload)
	if err != nil {
		return false, err
	}
	res, err := d.pair.W.ExecContext(ctx, `INSERT INTO messages
		(id, peer_id, direction, content, sent_at, received_at) VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO NOTHING`, m.ID, m.PeerID, m.Direction, sealed, m.SentAt, m.ReceivedAt)
	if err != nil {
		return false, sqlite.Convert(err)
	}
	n, err := res.RowsAffected()
	return n == 1, sqlite.Convert(err)
}

// History returns the last n messages with peerID, oldest first.
func (d *DB) History(ctx context.Context, peerID string, n int) ([]Message, error) {
	rows, err := d.pair.R.QueryContext(ctx, `SELECT id, peer_id, direction, content, sent_at, received_at FROM (
		SELECT * FROM messages WHERE peer_id = ? ORDER BY seq DESC LIMIT ?
	) ORDER BY seq ASC`, peerID, n)
	if err != nil {
		return nil, sqlite.Convert(err)
	}
	defer rows.Close()
	var out []Message
	for rows.Next() {
		var m Message
		var sealed []byte
		if err := rows.Scan(&m.ID, &m.PeerID, &m.Direction, &sealed, &m.SentAt, &m.ReceivedAt); err != nil {
			return nil, sqlite.Convert(err)
		}
		if m.Payload, err = mcrypto.OpenField(d.key, contentAAD(m.ID), sealed); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, sqlite.Convert(rows.Err())
}

func fsSub(f fs.FS, dir string) (fs.FS, error) { return fs.Sub(f, dir) }
