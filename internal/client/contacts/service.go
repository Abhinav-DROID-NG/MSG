package contacts

import (
	"bytes"
	"context"
	"errors"
	"fmt"

	"github.com/Abhinav-DROID-NG/MSG/internal/client/localdb"
	"github.com/Abhinav-DROID-NG/MSG/internal/mcrypto"
	"github.com/Abhinav-DROID-NG/MSG/internal/platform/clock"
	"github.com/Abhinav-DROID-NG/MSG/internal/proto"
)

// Errors callers branch on.
var (
	// ErrKeyMismatch means the server returned keys that differ from the
	// pinned ones.
	ErrKeyMismatch = errors.New("key mismatch")
	// ErrNotContact means the user is not in the contact list.
	ErrNotContact = errors.New("not in your contacts")
)

// MismatchError describes a pinned-key mismatch.
type MismatchError struct {
	Username string
	Pinned   string // fingerprint of the pinned keys
	Received string // fingerprint of the keys the server sent
}

// Error implements error.
func (e *MismatchError) Error() string {
	return fmt.Sprintf("the server returned different keys for %q than the ones pinned on first contact; "+
		"refusing to use them (pinned %s, received %s)", e.Username, e.Pinned, e.Received)
}

// Unwrap makes errors.Is(err, ErrKeyMismatch) true.
func (e *MismatchError) Unwrap() error { return ErrKeyMismatch }

// API is the part of the relay API this feature uses.
type API interface {
	User(ctx context.Context, username string) (proto.PublicUser, error)
	AddContact(ctx context.Context, username string) (proto.PublicUser, error)
	Contacts(ctx context.Context) ([]proto.PublicUser, error)
}

// Store is the local persistence this feature uses.
type Store interface {
	PeerByID(ctx context.Context, userID string) (localdb.Peer, error)
	PeerByUsername(ctx context.Context, username string) (localdb.Peer, error)
	InsertPeer(ctx context.Context, p localdb.Peer) error
	SetContact(ctx context.Context, userID string) error
	Contacts(ctx context.Context) ([]localdb.Peer, error)
}

// Service implements find, add, list and key pinning.
type Service struct {
	api    API
	store  Store
	clk    clock.Clock
	selfID string
}

// NewService returns a Service for the account selfID.
func NewService(api API, store Store, clk clock.Clock, selfID string) *Service {
	return &Service{api: api, store: store, clk: clk, selfID: selfID}
}

// Find looks a user up on the server and pins their keys.
func (s *Service) Find(ctx context.Context, username string) (localdb.Peer, error) {
	name, err := proto.ValidateUsername(username)
	if err != nil {
		return localdb.Peer{}, err
	}
	u, err := s.api.User(ctx, name)
	if err != nil {
		return localdb.Peer{}, err
	}
	return s.pin(ctx, u)
}

// Add adds username to the contact list on the server and locally.
func (s *Service) Add(ctx context.Context, username string) (localdb.Peer, error) {
	p, err := s.Find(ctx, username)
	if err != nil {
		return localdb.Peer{}, err
	}
	if p.UserID == s.selfID {
		return localdb.Peer{}, proto.Invalidf("you cannot add yourself as a contact")
	}
	u, err := s.api.AddContact(ctx, p.Username)
	if err != nil {
		return localdb.Peer{}, err
	}
	if _, err := s.pin(ctx, u); err != nil {
		return localdb.Peer{}, err
	}
	if err := s.store.SetContact(ctx, p.UserID); err != nil {
		return localdb.Peer{}, err
	}
	p.IsContact = true
	return p, nil
}

// List fetches the contact list from the server, pins and verifies every
// entry, and returns it.
func (s *Service) List(ctx context.Context) ([]localdb.Peer, error) {
	users, err := s.api.Contacts(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]localdb.Peer, 0, len(users))
	for _, u := range users {
		p, err := s.pin(ctx, u)
		if err != nil {
			return nil, err
		}
		if !p.IsContact {
			if err := s.store.SetContact(ctx, p.UserID); err != nil {
				return nil, err
			}
			p.IsContact = true
		}
		out = append(out, p)
	}
	return out, nil
}

// Contact returns a pinned contact by username without contacting the
// server. It fails with ErrNotContact for anyone else.
func (s *Service) Contact(ctx context.Context, username string) (localdb.Peer, error) {
	p, err := s.store.PeerByUsername(ctx, proto.NormalizeUsername(username))
	if errors.Is(err, proto.ErrNotFound) || (err == nil && !p.IsContact) {
		return localdb.Peer{}, fmt.Errorf("%w: %s (add them with: msg add %s)", ErrNotContact, username, username)
	}
	return p, err
}

// Known returns any pinned user by username without contacting the server.
func (s *Service) Known(ctx context.Context, username string) (localdb.Peer, error) {
	return s.store.PeerByUsername(ctx, proto.NormalizeUsername(username))
}

// Sender returns the pinned peer for an incoming message from userID. If
// the sender is unknown it is fetched by username, pinned, and must have
// the expected ID.
func (s *Service) Sender(ctx context.Context, userID, username string) (localdb.Peer, error) {
	p, err := s.store.PeerByID(ctx, userID)
	if err == nil || !errors.Is(err, proto.ErrNotFound) {
		return p, err
	}
	name, err := proto.ValidateUsername(username)
	if err != nil {
		return localdb.Peer{}, err
	}
	u, err := s.api.User(ctx, name)
	if err != nil {
		return localdb.Peer{}, err
	}
	if u.ID != userID {
		return localdb.Peer{}, fmt.Errorf("%w: server reported sender %q with a different user id", ErrKeyMismatch, name)
	}
	return s.pin(ctx, u)
}

// pin verifies a user's bundle and pins it, or checks it against the
// pinned copy.
func (s *Service) pin(ctx context.Context, u proto.PublicUser) (localdb.Peer, error) {
	if _, err := mcrypto.VerifyBundle(u.Bundle); err != nil {
		return localdb.Peer{}, fmt.Errorf("%w: server sent an invalid key bundle for %q", ErrKeyMismatch, u.Username)
	}
	if !proto.ValidID(u.ID) {
		return localdb.Peer{}, fmt.Errorf("%w: server sent an invalid user id", proto.ErrInternal)
	}
	name := proto.NormalizeUsername(u.Username)
	if pinned, err := s.store.PeerByID(ctx, u.ID); err == nil {
		if pinned.Username != name || !sameBundle(pinned.Bundle, u.Bundle) {
			return localdb.Peer{}, mismatch(name, pinned.Bundle, u.Bundle)
		}
		return pinned, nil
	} else if !errors.Is(err, proto.ErrNotFound) {
		return localdb.Peer{}, err
	}
	if other, err := s.store.PeerByUsername(ctx, name); err == nil {
		return localdb.Peer{}, mismatch(name, other.Bundle, u.Bundle)
	} else if !errors.Is(err, proto.ErrNotFound) {
		return localdb.Peer{}, err
	}
	p := localdb.Peer{UserID: u.ID, Username: name, Bundle: u.Bundle, FirstSeen: clock.Millis(s.clk.Now())}
	if err := s.store.InsertPeer(ctx, p); err != nil {
		return localdb.Peer{}, err
	}
	return p, nil
}

func sameBundle(a, b proto.Bundle) bool {
	return bytes.Equal(a.SignPub, b.SignPub) && bytes.Equal(a.DHPub, b.DHPub)
}

func mismatch(username string, pinned, received proto.Bundle) error {
	return &MismatchError{Username: username, Pinned: mcrypto.Fingerprint(pinned), Received: mcrypto.Fingerprint(received)}
}
