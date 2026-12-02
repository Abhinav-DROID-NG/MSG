package messaging

import (
	"context"
	"fmt"
	"time"

	"github.com/Abhinav-DROID-NG/MSG/internal/platform/clock"
	"github.com/Abhinav-DROID-NG/MSG/internal/proto"
)

// Store is the persistence the service needs.
type Store interface {
	IsContact(ctx context.Context, userID, contactID string) (bool, error)
	Enqueue(ctx context.Context, it QueueItem) (bool, error)
	Pending(ctx context.Context, recipientID string, now int64, limit int) ([]proto.InboxItem, error)
	Ack(ctx context.Context, recipientID string, messageIDs []string) (int, error)
}

// Service implements send, inbox and ack.
type Service struct {
	store    Store
	notifier *Notifier
	clk      clock.Clock
}

// NewService returns a Service.
func NewService(store Store, notifier *Notifier, clk clock.Clock) *Service {
	return &Service{store: store, notifier: notifier, clk: clk}
}

// Send queues a raw envelope from senderID. It returns proto.ResultQueued
// or proto.ResultDuplicate.
func (s *Service) Send(ctx context.Context, senderID string, raw []byte) (string, error) {
	env, err := proto.DecodeEnvelope(raw)
	if err != nil {
		return "", err
	}
	if env.From != senderID {
		return "", fmt.Errorf("%w: envelope sender is not the authenticated user", proto.ErrForbidden)
	}
	ok, err := s.store.IsContact(ctx, senderID, env.To)
	if err != nil {
		return "", err
	}
	if !ok {
		return "", fmt.Errorf("%w: recipient is not in your contacts", proto.ErrForbidden)
	}
	now := s.clk.Now()
	inserted, err := s.store.Enqueue(ctx, QueueItem{
		MessageID: env.MID, SenderID: senderID, RecipientID: env.To, Envelope: raw,
		QueuedAt: clock.Millis(now), ExpiresAt: clock.Millis(now.Add(proto.MessageRetention)),
	})
	if err != nil {
		return "", err
	}
	if !inserted {
		return proto.ResultDuplicate, nil
	}
	s.notifier.Notify(env.To)
	return proto.ResultQueued, nil
}

// Inbox returns pending envelopes for userID. If none are pending it waits
// up to wait for one to arrive, then returns an empty list. It also returns
// early, empty, when the service is shut down.
func (s *Service) Inbox(ctx context.Context, userID string, wait time.Duration, limit int) ([]proto.InboxItem, error) {
	if limit <= 0 || limit > proto.MaxInboxLimit {
		limit = proto.MaxInboxLimit
	}
	var deadline <-chan time.Time
	if wait > 0 {
		ch, stop := s.clk.After(wait)
		defer stop()
		deadline = ch
	}
	for {
		// Subscribe before querying so a message that arrives in between
		// still wakes us.
		woken, release := s.notifier.Subscribe(userID)
		items, err := s.store.Pending(ctx, userID, clock.Millis(s.clk.Now()), limit)
		if err != nil || len(items) > 0 || deadline == nil {
			release()
			return items, err
		}
		select {
		case <-woken:
			release()
		case <-deadline:
			release()
			return items, nil
		case <-s.notifier.Done():
			release()
			return items, nil
		case <-ctx.Done():
			release()
			return nil, ctx.Err()
		}
	}
}

// Ack deletes acknowledged envelopes for userID.
func (s *Service) Ack(ctx context.Context, userID string, ids []string) (int, error) {
	if len(ids) > proto.MaxAckIDs {
		return 0, proto.Invalidf("at most %d message ids per acknowledgement", proto.MaxAckIDs)
	}
	for _, id := range ids {
		if !proto.ValidID(id) {
			return 0, proto.Invalidf("invalid message id")
		}
	}
	return s.store.Ack(ctx, userID, ids)
}

// Close wakes every waiting inbox request; call it before shutting down.
func (s *Service) Close() { s.notifier.Close() }
