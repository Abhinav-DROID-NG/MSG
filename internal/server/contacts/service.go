package contacts

import (
	"context"

	"github.com/Abhinav-DROID-NG/MSG/internal/platform/clock"
	"github.com/Abhinav-DROID-NG/MSG/internal/proto"
)

// Store is the persistence the service needs.
type Store interface {
	UserByUsername(ctx context.Context, username string) (proto.PublicUser, error)
	Add(ctx context.Context, userID, contactID string, now int64) error
	List(ctx context.Context, userID string) ([]proto.PublicUser, error)
}

// Service implements find, add and list.
type Service struct {
	store Store
	clk   clock.Clock
}

// NewService returns a Service.
func NewService(store Store, clk clock.Clock) *Service { return &Service{store: store, clk: clk} }

// Find looks a user up by username.
func (s *Service) Find(ctx context.Context, username string) (proto.PublicUser, error) {
	name, err := proto.ValidateUsername(username)
	if err != nil {
		return proto.PublicUser{}, err
	}
	return s.store.UserByUsername(ctx, name)
}

// Add adds username to userID's contacts and returns the contact.
func (s *Service) Add(ctx context.Context, userID, username string) (proto.PublicUser, error) {
	u, err := s.Find(ctx, username)
	if err != nil {
		return proto.PublicUser{}, err
	}
	if u.ID == userID {
		return proto.PublicUser{}, proto.Invalidf("you cannot add yourself as a contact")
	}
	if err := s.store.Add(ctx, userID, u.ID, clock.Millis(s.clk.Now())); err != nil {
		return proto.PublicUser{}, err
	}
	return u, nil
}

// List returns userID's contacts.
func (s *Service) List(ctx context.Context, userID string) ([]proto.PublicUser, error) {
	return s.store.List(ctx, userID)
}
