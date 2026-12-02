package janitor

import (
	"context"
	"log/slog"
	"time"

	"github.com/Abhinav-DROID-NG/MSG/internal/platform/clock"
	"github.com/Abhinav-DROID-NG/MSG/internal/platform/sqlite"
)

// DefaultInterval is how often the janitor runs.
const DefaultInterval = 10 * time.Minute

// Store deletes expired rows.
type Store interface {
	DeleteExpiredSessions(ctx context.Context, now int64) (int64, error)
	DeleteExpiredMessages(ctx context.Context, now int64) (int64, error)
}

// SQLStore implements Store on the relay database.
type SQLStore struct{ db *sqlite.Pair }

// NewSQLStore returns a store using db.
func NewSQLStore(db *sqlite.Pair) *SQLStore { return &SQLStore{db: db} }

// DeleteExpiredSessions deletes sessions whose expiry has passed.
func (s *SQLStore) DeleteExpiredSessions(ctx context.Context, now int64) (int64, error) {
	return s.exec(ctx, `DELETE FROM sessions WHERE expires_at <= ?`, now)
}

// DeleteExpiredMessages deletes queued envelopes whose expiry has passed.
func (s *SQLStore) DeleteExpiredMessages(ctx context.Context, now int64) (int64, error) {
	return s.exec(ctx, `DELETE FROM queue WHERE expires_at <= ?`, now)
}

func (s *SQLStore) exec(ctx context.Context, q string, now int64) (int64, error) {
	res, err := s.db.W.ExecContext(ctx, q, now)
	if err != nil {
		return 0, sqlite.Convert(err)
	}
	n, err := res.RowsAffected()
	return n, sqlite.Convert(err)
}

// Janitor periodically removes expired data.
type Janitor struct {
	store    Store
	clk      clock.Clock
	interval time.Duration
	log      *slog.Logger
}

// New returns a Janitor. interval <= 0 means DefaultInterval.
func New(store Store, clk clock.Clock, interval time.Duration, log *slog.Logger) *Janitor {
	if interval <= 0 {
		interval = DefaultInterval
	}
	return &Janitor{store: store, clk: clk, interval: interval, log: log}
}

// RunOnce deletes expired sessions and messages and returns the counts.
func (j *Janitor) RunOnce(ctx context.Context) (sessions, messages int64, err error) {
	now := clock.Millis(j.clk.Now())
	if sessions, err = j.store.DeleteExpiredSessions(ctx, now); err != nil {
		return 0, 0, err
	}
	if messages, err = j.store.DeleteExpiredMessages(ctx, now); err != nil {
		return sessions, 0, err
	}
	return sessions, messages, nil
}

// Run calls RunOnce immediately and then every interval until ctx is done.
func (j *Janitor) Run(ctx context.Context) {
	t := j.clk.NewTicker(j.interval)
	defer t.Stop()
	for {
		s, m, err := j.RunOnce(ctx)
		switch {
		case err != nil && ctx.Err() == nil:
			j.log.ErrorContext(ctx, "janitor run failed", "err", err)
		case s > 0 || m > 0:
			j.log.InfoContext(ctx, "janitor removed expired data", "sessions", s, "messages", m)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C():
		}
	}
}
