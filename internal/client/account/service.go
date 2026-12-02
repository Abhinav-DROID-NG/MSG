package account

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"

	"github.com/Abhinav-DROID-NG/MSG/internal/client/keystore"
	"github.com/Abhinav-DROID-NG/MSG/internal/mcrypto"
	"github.com/Abhinav-DROID-NG/MSG/internal/platform/clock"
	"github.com/Abhinav-DROID-NG/MSG/internal/proto"
)

// Errors callers branch on.
var (
	// ErrNotLoggedIn means the keystore holds no session token.
	ErrNotLoggedIn = errors.New("not logged in")
	// ErrKeystoreExists means register was run where a keystore exists.
	ErrKeystoreExists = errors.New("a keystore already exists")
)

// API is the part of the relay API this feature uses.
type API interface {
	ServerURL() string
	Register(ctx context.Context, req proto.RegisterRequest) (proto.AuthResponse, error)
	Login(ctx context.Context, req proto.LoginRequest) (proto.AuthResponse, error)
	Logout(ctx context.Context) error
}

// Config holds the service's dependencies.
type Config struct {
	Keystore *keystore.Store
	Cache    *keystore.Cache
	// NewAPI returns a client for serverURL that sends token (may be "").
	NewAPI        func(serverURL, token string) (API, error)
	Clock         clock.Clock
	Rand          io.Reader
	KDFIterations int // keystore PBKDF2 iterations; 0 means the default
}

// Service implements the account flows.
type Service struct{ cfg Config }

// NewService returns a Service.
func NewService(cfg Config) *Service { return &Service{cfg: cfg} }

// Session is an unlocked keystore.
type Session struct {
	Keystore *mcrypto.Keystore
	Secrets  mcrypto.Secrets
	Key      []byte // derived keystore key
}

// Profile returns the session's profile.
func (s *Session) Profile() mcrypto.Profile { return s.Keystore.Profile }

// Wipe clears the session's secrets.
func (s *Session) Wipe() {
	s.Secrets.Wipe()
	mcrypto.Wipe(s.Key)
}

// HasKeystore reports whether the data directory already has a keystore,
// so callers can fail before asking for a password.
func (s *Service) HasKeystore() bool { return s.cfg.Keystore.Exists() }

// Register generates keys, writes the keystore, creates the account on the
// server, stores the session token and caches the unlock key.
func (s *Service) Register(ctx context.Context, serverURL, username, password string) (mcrypto.Profile, error) {
	if s.cfg.Keystore.Exists() {
		return mcrypto.Profile{}, fmt.Errorf("%w in %s; MSG keeps one account per data directory (use --home for another)",
			ErrKeystoreExists, filepath.Dir(s.cfg.Keystore.Path()))
	}
	name, err := proto.ValidateUsername(username)
	if err != nil {
		return mcrypto.Profile{}, err
	}
	if err := proto.ValidatePassword(password, name); err != nil {
		return mcrypto.Profile{}, err
	}
	api, err := s.cfg.NewAPI(serverURL, "")
	if err != nil {
		return mcrypto.Profile{}, err
	}
	id, err := mcrypto.NewIdentity(s.cfg.Rand)
	if err != nil {
		return mcrypto.Profile{}, err
	}
	defer id.Wipe()
	localKey, err := mcrypto.NewKey(s.cfg.Rand)
	if err != nil {
		return mcrypto.Profile{}, err
	}
	sess, err := s.createKeystore(name, api.ServerURL(), password, mcrypto.Secrets{
		SignSeed: id.SignSeed(), DHPriv: id.DHPrivate(), LocalKey: localKey,
	})
	if err != nil {
		return mcrypto.Profile{}, err
	}
	defer sess.Wipe()
	resp, err := api.Register(ctx, proto.RegisterRequest{Username: name, Password: password, Bundle: id.Bundle()})
	if err != nil {
		// Nothing on the server refers to these keys yet; start clean.
		return mcrypto.Profile{}, errors.Join(err, s.cfg.Keystore.Remove())
	}
	sess.Keystore.Profile.UserID = resp.User.ID
	sess.Secrets.Token = resp.Token
	if err := s.cfg.Keystore.Reseal(s.cfg.Rand, sess.Key, sess.Keystore, sess.Secrets); err != nil {
		return mcrypto.Profile{}, fmt.Errorf("account created but the keystore could not be updated: %w", err)
	}
	return sess.Keystore.Profile, s.cfg.Cache.Put(sess.Key)
}

// createKeystore writes a new keystore holding secrets, sealed under a key
// derived from password.
func (s *Service) createKeystore(username, serverURL, password string, secrets mcrypto.Secrets) (*Session, error) {
	params, err := mcrypto.NewKDFParams(s.cfg.Rand, s.cfg.KDFIterations)
	if err != nil {
		return nil, err
	}
	key, err := mcrypto.DeriveKeystoreKey(password, params)
	if err != nil {
		return nil, err
	}
	ks := &mcrypto.Keystore{V: mcrypto.KeystoreVersion, KDF: params,
		Profile: mcrypto.Profile{Username: username, ServerURL: serverURL}}
	if err := s.cfg.Keystore.Reseal(s.cfg.Rand, key, ks, secrets); err != nil {
		return nil, err
	}
	return &Session{Keystore: ks, Secrets: secrets, Key: key}, nil
}

// Login unlocks the existing keystore with password, logs in to the server
// and stores the new token. serverURL may be empty to use the keystore's.
func (s *Service) Login(ctx context.Context, serverURL, username, password string) (mcrypto.Profile, error) {
	ks, err := s.cfg.Keystore.Load()
	if errors.Is(err, keystore.ErrNoKeystore) {
		return mcrypto.Profile{}, fmt.Errorf("%w in %s: accounts are single-device, so log in where you registered "+
			"(or use --home to point at that data directory)", keystore.ErrNoKeystore, filepath.Dir(s.cfg.Keystore.Path()))
	}
	if err != nil {
		return mcrypto.Profile{}, err
	}
	if proto.NormalizeUsername(username) != ks.Profile.Username {
		return mcrypto.Profile{}, proto.Invalidf("this keystore belongs to %q", ks.Profile.Username)
	}
	if serverURL == "" {
		serverURL = ks.Profile.ServerURL
	}
	api, err := s.cfg.NewAPI(serverURL, "")
	if err != nil {
		return mcrypto.Profile{}, err
	}
	if api.ServerURL() != ks.Profile.ServerURL {
		return mcrypto.Profile{}, proto.Invalidf("this keystore belongs to server %s", ks.Profile.ServerURL)
	}
	sess, err := s.unlockWithPassword(ks, password)
	if err != nil {
		return mcrypto.Profile{}, err
	}
	defer sess.Wipe()
	resp, err := api.Login(ctx, proto.LoginRequest{Username: ks.Profile.Username, Password: password})
	if err != nil {
		return mcrypto.Profile{}, err
	}
	if resp.User.ID != ks.Profile.UserID {
		return mcrypto.Profile{}, fmt.Errorf("%w: server returned a different account", proto.ErrInternal)
	}
	sess.Secrets.Token = resp.Token
	if err := s.cfg.Keystore.Reseal(s.cfg.Rand, sess.Key, ks, sess.Secrets); err != nil {
		return mcrypto.Profile{}, err
	}
	return ks.Profile, s.cfg.Cache.Put(sess.Key)
}

func (s *Service) unlockWithPassword(ks *mcrypto.Keystore, password string) (*Session, error) {
	key, err := mcrypto.DeriveKeystoreKey(password, ks.KDF)
	if err != nil {
		return nil, err
	}
	sec, err := mcrypto.OpenSecrets(key, ks.Sealed)
	if err != nil {
		mcrypto.Wipe(key)
		return nil, err
	}
	return &Session{Keystore: ks, Secrets: sec, Key: key}, nil
}

// Unlock opens the keystore with the cached key, or else asks password()
// and caches the derived key. A nil password func means "do not prompt"
// and yields keystore.ErrLocked when nothing is cached.
func (s *Service) Unlock(password func() (string, error)) (*Session, error) {
	ks, err := s.cfg.Keystore.Load()
	if err != nil {
		return nil, err
	}
	if key, err := s.cfg.Cache.Get(); err == nil {
		if sec, err := mcrypto.OpenSecrets(key, ks.Sealed); err == nil {
			return &Session{Keystore: ks, Secrets: sec, Key: key}, nil
		}
		_ = s.cfg.Cache.Delete() // stale cache from an older keystore
	}
	if password == nil {
		return nil, keystore.ErrLocked
	}
	pw, err := password()
	if err != nil {
		return nil, err
	}
	sess, err := s.unlockWithPassword(ks, pw)
	if err != nil {
		return nil, err
	}
	return sess, s.cfg.Cache.Put(sess.Key)
}

// RequireLogin returns ErrNotLoggedIn if the session holds no token.
func RequireLogin(sess *Session) error {
	if sess.Secrets.Token == "" {
		return ErrNotLoggedIn
	}
	return nil
}

// Logout revokes the session on the server (an already invalid token is
// fine), clears the token from the keystore and deletes the unlock cache.
// The keystore and history stay on disk.
func (s *Service) Logout(ctx context.Context, sess *Session) error {
	if sess.Secrets.Token != "" {
		api, err := s.cfg.NewAPI(sess.Keystore.Profile.ServerURL, sess.Secrets.Token)
		if err != nil {
			return err
		}
		if err := api.Logout(ctx); err != nil && !errors.Is(err, proto.ErrUnauthorized) {
			return err
		}
		sess.Secrets.Token = ""
		if err := s.cfg.Keystore.Reseal(s.cfg.Rand, sess.Key, sess.Keystore, sess.Secrets); err != nil {
			return err
		}
	}
	return s.cfg.Cache.Delete()
}
