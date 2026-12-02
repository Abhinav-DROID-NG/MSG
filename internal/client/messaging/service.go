package messaging

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/Abhinav-DROID-NG/MSG/internal/client/localdb"
	"github.com/Abhinav-DROID-NG/MSG/internal/mcrypto"
	"github.com/Abhinav-DROID-NG/MSG/internal/platform/clock"
	"github.com/Abhinav-DROID-NG/MSG/internal/proto"
)

// API is the part of the relay API this feature uses.
type API interface {
	Send(ctx context.Context, env *proto.Envelope) (string, error)
	Inbox(ctx context.Context, wait time.Duration, limit int) ([]proto.InboxItem, error)
	Ack(ctx context.Context, messageIDs []string) (int, error)
}

// Peers resolves pinned users. It is implemented by the contacts feature.
type Peers interface {
	// Contact returns a pinned contact; sending requires one.
	Contact(ctx context.Context, username string) (localdb.Peer, error)
	// Sender returns the pinned sender of an incoming message, fetching
	// and pinning them if they are new.
	Sender(ctx context.Context, userID, username string) (localdb.Peer, error)
	// Known returns any pinned user without contacting the server.
	Known(ctx context.Context, username string) (localdb.Peer, error)
}

// Store is the local message history.
type Store interface {
	InsertMessage(ctx context.Context, m localdb.Message) (bool, error)
	History(ctx context.Context, peerID string, n int) ([]localdb.Message, error)
}

// Message is a message ready to display.
type Message struct {
	ID       string
	Peer     string // the other party's username
	Outgoing bool
	Text     string
	SentAt   time.Time
}

// Config holds the service's dependencies.
type Config struct {
	API    API
	Peers  Peers
	Store  Store
	Self   *mcrypto.Identity
	SelfID string
	Clock  clock.Clock
	Rand   io.Reader
}

// Service implements send, receive and history.
type Service struct{ cfg Config }

// NewService returns a Service.
func NewService(cfg Config) *Service { return &Service{cfg: cfg} }

// Send encrypts text for a contact, submits it and records it in history.
func (s *Service) Send(ctx context.Context, username, text string) (Message, error) {
	payload, err := proto.EncodeText(text)
	if err != nil {
		return Message{}, err
	}
	peer, err := s.cfg.Peers.Contact(ctx, username)
	if err != nil {
		return Message{}, err
	}
	keys, err := mcrypto.VerifyBundle(peer.Bundle)
	if err != nil {
		return Message{}, err
	}
	mid, err := proto.NewID(s.cfg.Rand)
	if err != nil {
		return Message{}, err
	}
	now := s.cfg.Clock.Now()
	env, err := mcrypto.Seal(s.cfg.Rand, s.cfg.Self, s.cfg.SelfID, mcrypto.Peer{ID: peer.UserID, Keys: keys}, mid, clock.Millis(now), payload)
	if err != nil {
		return Message{}, err
	}
	if _, err := s.cfg.API.Send(ctx, env); err != nil {
		return Message{}, err
	}
	_, err = s.cfg.Store.InsertMessage(ctx, localdb.Message{
		ID: mid, PeerID: peer.UserID, Direction: localdb.DirOut, Payload: payload,
		SentAt: env.TS, ReceivedAt: env.TS,
	})
	if err != nil {
		return Message{}, fmt.Errorf("message sent but not saved to history: %w", err)
	}
	return Message{ID: mid, Peer: peer.Username, Outgoing: true, Text: text, SentAt: now}, nil
}

// Receive fetches pending envelopes (long-polling up to wait), verifies,
// decrypts and stores them, then acknowledges the batch. It returns the
// newly stored messages and one warning per envelope that was dropped.
// Envelopes that fail verification are acknowledged so they are not
// retried forever.
func (s *Service) Receive(ctx context.Context, wait time.Duration) ([]Message, []string, error) {
	items, err := s.cfg.API.Inbox(ctx, wait, proto.MaxInboxLimit)
	if err != nil {
		return nil, nil, err
	}
	var (
		msgs     []Message
		warnings []string
		ack      []string
	)
	for _, it := range items {
		m, mid, err := s.accept(ctx, it)
		switch {
		case err == nil:
			if m != nil {
				msgs = append(msgs, *m)
			}
		case isTransient(ctx, err):
			// Leave it queued; the next Receive retries it.
			s.ackBestEffort(ctx, ack)
			return msgs, warnings, err
		default:
			warnings = append(warnings, fmt.Sprintf("dropped a message from %q: %v", it.FromUsername, err))
		}
		if mid != "" {
			ack = append(ack, mid)
		}
	}
	if len(ack) > 0 {
		if _, err := s.cfg.API.Ack(ctx, ack); err != nil {
			return msgs, warnings, err
		}
	}
	return msgs, warnings, nil
}

func (s *Service) ackBestEffort(ctx context.Context, ids []string) {
	if len(ids) > 0 {
		_, _ = s.cfg.API.Ack(ctx, ids)
	}
}

// isTransient reports errors that mean "try again later" rather than "this
// envelope is bad".
func isTransient(ctx context.Context, err error) bool {
	return ctx.Err() != nil || errors.Is(err, proto.ErrUnreachable) ||
		errors.Is(err, proto.ErrUnauthorized) || errors.Is(err, proto.ErrRateLimited) ||
		errors.Is(err, proto.ErrInternal)
}

// accept processes one inbox item. It returns the message if it was newly
// stored (nil for a duplicate) and the message ID to acknowledge ("" if the
// envelope is too broken to have one).
func (s *Service) accept(ctx context.Context, it proto.InboxItem) (*Message, string, error) {
	env, err := proto.DecodeEnvelope(it.Envelope)
	if err != nil {
		var head struct {
			MID string `json:"mid"`
		}
		if json.Unmarshal(it.Envelope, &head) == nil && proto.ValidID(head.MID) {
			return nil, head.MID, errors.New("malformed envelope")
		}
		return nil, "", errors.New("malformed envelope without a message id")
	}
	peer, err := s.cfg.Peers.Sender(ctx, env.From, it.FromUsername)
	if err != nil {
		return nil, env.MID, err
	}
	keys, err := mcrypto.VerifyBundle(peer.Bundle)
	if err != nil {
		return nil, env.MID, err
	}
	pt, err := mcrypto.Open(s.cfg.Self, s.cfg.SelfID, mcrypto.Peer{ID: peer.UserID, Keys: keys}, env)
	if err != nil {
		return nil, env.MID, errors.New("signature or decryption check failed")
	}
	_, text, err := proto.DecodePayload(pt)
	if err != nil {
		return nil, env.MID, errors.New("invalid payload")
	}
	inserted, err := s.cfg.Store.InsertMessage(ctx, localdb.Message{
		ID: env.MID, PeerID: peer.UserID, Direction: localdb.DirIn, Payload: pt,
		SentAt: env.TS, ReceivedAt: clock.Millis(s.cfg.Clock.Now()),
	})
	if err != nil {
		return nil, "", fmt.Errorf("%w: store message: %v", proto.ErrInternal, err)
	}
	if !inserted {
		return nil, env.MID, nil
	}
	return &Message{ID: env.MID, Peer: peer.Username, Text: text, SentAt: time.UnixMilli(env.TS)}, env.MID, nil
}

// History returns the last n messages exchanged with username, oldest first.
func (s *Service) History(ctx context.Context, username string, n int) ([]Message, error) {
	peer, err := s.cfg.Peers.Known(ctx, username)
	if errors.Is(err, proto.ErrNotFound) {
		return nil, fmt.Errorf("%w: no conversation with %s", proto.ErrNotFound, username)
	}
	if err != nil {
		return nil, err
	}
	stored, err := s.cfg.Store.History(ctx, peer.UserID, n)
	if err != nil {
		return nil, err
	}
	out := make([]Message, 0, len(stored))
	for _, m := range stored {
		text := proto.UnsupportedText
		if _, t, err := proto.DecodePayload(m.Payload); err == nil {
			text = t
		}
		out = append(out, Message{ID: m.ID, Peer: peer.Username, Outgoing: m.Direction == localdb.DirOut,
			Text: text, SentAt: time.UnixMilli(m.SentAt)})
	}
	return out, nil
}
