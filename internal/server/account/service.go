package account

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"time"

	"github.com/Abhinav-DROID-NG/MSG/internal/mcrypto"
	"github.com/Abhinav-DROID-NG/MSG/internal/platform/clock"
	"github.com/Abhinav-DROID-NG/MSG/internal/proto"
)

// DefaultSessionTTL is how long a session token is valid.
const DefaultSessionTTL = 30 * 24 * time.Hour

// touchInterval limits last_seen_at updates to one per session per minute.
const touchInterval = time.Minute

// Store is the persistence the service needs.
type Store interface {
	CreateUser(ctx context.Context, u User, sess Session) error
	UserByUsername(ctx context.Context, username string) (User, error)
	SetPasswordHash(ctx context.Context, userID, hash string) error
	CreateSession(ctx context.Context, sess Session) error
	SessionByTokenHash(ctx context.Context, tokenHash string) (Session, error)
	TouchSession(ctx context.Context, id string, now int64) error
	DeleteSession(ctx context.Context, id string) error
}

// Config configures the service.
type Config struct {
	SessionTTL time.Duration // DefaultSessionTTL if zero
	Hasher     mcrypto.Hasher
	Clock      clock.Clock
	Rand       io.Reader
	Logger     *slog.Logger
}

// Service implements registration, login, logout and authentication.
type Service struct {
	store     Store
	cfg       Config
	lock      *lockout
	dummyHash string
}

// NewService returns a Service. It computes a dummy password hash used to
// equalize login timing for unknown usernames.
func NewService(store Store, cfg Config) (*Service, error) {
	if cfg.SessionTTL <= 0 {
		cfg.SessionTTL = DefaultSessionTTL
	}
	dummy, err := cfg.Hasher.Hash("dummy password for timing equalization")
	if err != nil {
		return nil, fmt.Errorf("account: dummy hash: %w", err)
	}
	return &Service{store: store, cfg: cfg, lock: newLockout(), dummyHash: dummy}, nil
}

// LockedError is returned while a username is locked after failed logins.
type LockedError struct{ Wait time.Duration }

// Error implements error.
func (e *LockedError) Error() string { return "too many failed logins; try again later" }

// Unwrap makes errors.Is(err, proto.ErrRateLimited) true.
func (e *LockedError) Unwrap() error { return proto.ErrRateLimited }

// RetryAfter reports the remaining lock time.
func (e *LockedError) RetryAfter() time.Duration { return e.Wait }

// Register creates an account and its first session.
func (s *Service) Register(ctx context.Context, req proto.RegisterRequest) (proto.AuthResponse, error) {
	username, err := proto.ValidateUsername(req.Username)
	if err != nil {
		return proto.AuthResponse{}, err
	}
	if err := proto.ValidatePassword(req.Password, username); err != nil {
		return proto.AuthResponse{}, err
	}
	if _, err := mcrypto.VerifyBundle(req.Bundle); err != nil {
		return proto.AuthResponse{}, proto.Invalidf("invalid key bundle")
	}
	hash, err := s.cfg.Hasher.Hash(req.Password)
	if err != nil {
		return proto.AuthResponse{}, err
	}
	id, err := proto.NewID(s.cfg.Rand)
	if err != nil {
		return proto.AuthResponse{}, err
	}
	now := s.cfg.Clock.Now()
	u := User{ID: id, Username: username, PasswordHash: hash, Bundle: req.Bundle, CreatedAt: clock.Millis(now)}
	token, sess, err := s.newSession(id, now)
	if err != nil {
		return proto.AuthResponse{}, err
	}
	if err := s.store.CreateUser(ctx, u, sess); err != nil {
		return proto.AuthResponse{}, err
	}
	s.cfg.Logger.InfoContext(ctx, "account registered", "user_id", id)
	return authResponse(token, sess, u), nil
}

// Login verifies the password and creates a new session. Unknown usernames
// and wrong passwords produce the same error and similar timing.
func (s *Service) Login(ctx context.Context, req proto.LoginRequest) (proto.AuthResponse, error) {
	username := proto.NormalizeUsername(req.Username)
	now := s.cfg.Clock.Now()
	if wait := s.lock.locked(username, now); wait > 0 {
		return proto.AuthResponse{}, &LockedError{Wait: wait}
	}
	u, err := s.store.UserByUsername(ctx, username)
	if err != nil && !errors.Is(err, proto.ErrNotFound) {
		return proto.AuthResponse{}, err
	}
	hash := u.PasswordHash
	if err != nil {
		hash = s.dummyHash
	}
	ok, rehash, verr := s.cfg.Hasher.Verify(hash, req.Password)
	if verr != nil || !ok || u.ID == "" {
		s.lock.fail(username, now)
		return proto.AuthResponse{}, fmt.Errorf("%w: wrong username or password", proto.ErrUnauthorized)
	}
	s.lock.succeed(username)
	if rehash {
		s.rehash(ctx, u.ID, req.Password)
	}
	token, sess, err := s.newSession(u.ID, now)
	if err != nil {
		return proto.AuthResponse{}, err
	}
	if err := s.store.CreateSession(ctx, sess); err != nil {
		return proto.AuthResponse{}, err
	}
	return authResponse(token, sess, u), nil
}

// rehash upgrades a stale password hash. Failure is logged, not fatal.
func (s *Service) rehash(ctx context.Context, userID, password string) {
	hash, err := s.cfg.Hasher.Hash(password)
	if err == nil {
		err = s.store.SetPasswordHash(ctx, userID, hash)
	}
	if err != nil {
		s.cfg.Logger.WarnContext(ctx, "password rehash failed", "user_id", userID, "err", err)
	}
}

// Logout revokes a session.
func (s *Service) Logout(ctx context.Context, sessionID string) error {
	return s.store.DeleteSession(ctx, sessionID)
}

// Authenticate resolves a bearer token to its user and session IDs.
func (s *Service) Authenticate(ctx context.Context, token string) (userID, sessionID string, err error) {
	if !strings.HasPrefix(token, proto.TokenPrefix) || len(token) > 128 {
		return "", "", proto.ErrUnauthorized
	}
	sess, err := s.store.SessionByTokenHash(ctx, HashToken(token))
	if errors.Is(err, proto.ErrNotFound) {
		return "", "", proto.ErrUnauthorized
	}
	if err != nil {
		return "", "", err
	}
	now := s.cfg.Clock.Now()
	if clock.Millis(now) >= sess.ExpiresAt {
		return "", "", fmt.Errorf("%w: session expired", proto.ErrUnauthorized)
	}
	if clock.Millis(now)-sess.LastSeenAt >= touchInterval.Milliseconds() {
		if err := s.store.TouchSession(ctx, sess.ID, clock.Millis(now)); err != nil {
			s.cfg.Logger.WarnContext(ctx, "session touch failed", "err", err)
		}
	}
	return sess.UserID, sess.ID, nil
}

// newSession creates a token and the session row that stores its hash.
func (s *Service) newSession(userID string, now time.Time) (string, Session, error) {
	raw := make([]byte, 32)
	if _, err := io.ReadFull(s.cfg.Rand, raw); err != nil {
		return "", Session{}, fmt.Errorf("account: token: %w", err)
	}
	token := proto.TokenPrefix + base64.RawURLEncoding.EncodeToString(raw)
	mcrypto.Wipe(raw)
	id, err := proto.NewID(s.cfg.Rand)
	if err != nil {
		return "", Session{}, err
	}
	ms := clock.Millis(now)
	return token, Session{
		ID: id, TokenHash: HashToken(token), UserID: userID,
		CreatedAt: ms, ExpiresAt: clock.Millis(now.Add(s.cfg.SessionTTL)), LastSeenAt: ms,
	}, nil
}

// HashToken returns the hex SHA-256 of a session token, the form stored by
// the relay.
func HashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func authResponse(token string, sess Session, u User) proto.AuthResponse {
	return proto.AuthResponse{Token: token, ExpiresAt: sess.ExpiresAt, User: proto.User{ID: u.ID, Username: u.Username}}
}
