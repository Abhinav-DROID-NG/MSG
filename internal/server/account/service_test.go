package account

import (
	"context"
	"crypto/rand"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Abhinav-DROID-NG/MSG/internal/mcrypto"
	"github.com/Abhinav-DROID-NG/MSG/internal/platform/clock"
	"github.com/Abhinav-DROID-NG/MSG/internal/platform/logging"
	"github.com/Abhinav-DROID-NG/MSG/internal/proto"
)

// fakeStore is an in-memory Store.
type fakeStore struct {
	mu       sync.Mutex
	users    map[string]User // by lowercase username
	sessions map[string]Session
	failNext error
}

func newFakeStore() *fakeStore {
	return &fakeStore{users: map[string]User{}, sessions: map[string]Session{}}
}

func (f *fakeStore) err() error {
	err := f.failNext
	f.failNext = nil
	return err
}

func (f *fakeStore) CreateUser(_ context.Context, u User, s Session) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.err(); err != nil {
		return err
	}
	if _, ok := f.users[u.Username]; ok {
		return proto.ErrConflict
	}
	f.users[u.Username] = u
	f.sessions[s.TokenHash] = s
	return nil
}

func (f *fakeStore) UserByUsername(_ context.Context, name string) (User, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.err(); err != nil {
		return User{}, err
	}
	u, ok := f.users[strings.ToLower(name)]
	if !ok {
		return User{}, proto.ErrNotFound
	}
	return u, nil
}

func (f *fakeStore) SetPasswordHash(_ context.Context, id, hash string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for k, u := range f.users {
		if u.ID == id {
			u.PasswordHash = hash
			f.users[k] = u
		}
	}
	return nil
}

func (f *fakeStore) CreateSession(_ context.Context, s Session) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.err(); err != nil {
		return err
	}
	f.sessions[s.TokenHash] = s
	return nil
}

func (f *fakeStore) SessionByTokenHash(_ context.Context, h string) (Session, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.err(); err != nil {
		return Session{}, err
	}
	s, ok := f.sessions[h]
	if !ok {
		return Session{}, proto.ErrNotFound
	}
	return s, nil
}

func (f *fakeStore) TouchSession(_ context.Context, id string, now int64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for k, s := range f.sessions {
		if s.ID == id {
			s.LastSeenAt = now
			f.sessions[k] = s
		}
	}
	return nil
}

func (f *fakeStore) DeleteSession(_ context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for k, s := range f.sessions {
		if s.ID == id {
			delete(f.sessions, k)
		}
	}
	return nil
}

var epoch = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

func newTestService(t *testing.T, iter int) (*Service, *fakeStore, *clock.Fake) {
	t.Helper()
	st := newFakeStore()
	clk := clock.NewFake(epoch)
	svc, err := NewService(st, Config{
		Hasher: mcrypto.Hasher{Iterations: iter, Rand: rand.Reader},
		Clock:  clk, Rand: rand.Reader, Logger: logging.Discard(),
	})
	if err != nil {
		t.Fatal(err)
	}
	return svc, st, clk
}

func bundle(t *testing.T) proto.Bundle {
	t.Helper()
	id, err := mcrypto.NewIdentity(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return id.Bundle()
}

const goodPassword = "correct horse battery"

func TestRegister(t *testing.T) {
	ctx := context.Background()
	svc, st, _ := newTestService(t, 1000)
	resp, err := svc.Register(ctx, proto.RegisterRequest{Username: " Alice ", Password: goodPassword, Bundle: bundle(t)})
	if err != nil {
		t.Fatal(err)
	}
	if resp.User.Username != "alice" || !strings.HasPrefix(resp.Token, "mst_") || resp.ExpiresAt != epoch.Add(DefaultSessionTTL).UnixMilli() {
		t.Fatalf("resp = %+v", resp)
	}
	if _, ok := st.sessions[HashToken(resp.Token)]; !ok {
		t.Fatal("only the token hash should be stored, and it was not found")
	}
	for k := range st.sessions {
		if strings.Contains(k, resp.Token) {
			t.Fatal("raw token stored")
		}
	}
	bad := []proto.RegisterRequest{
		{Username: "x", Password: goodPassword, Bundle: bundle(t)},
		{Username: "bob", Password: "short", Bundle: bundle(t)},
		{Username: "bob", Password: goodPassword, Bundle: proto.Bundle{}},
	}
	for _, req := range bad {
		if _, err := svc.Register(ctx, req); !errors.Is(err, proto.ErrInvalid) {
			t.Errorf("Register(%q) = %v", req.Username, err)
		}
	}
	if _, err := svc.Register(ctx, proto.RegisterRequest{Username: "ALICE", Password: goodPassword, Bundle: bundle(t)}); !errors.Is(err, proto.ErrConflict) {
		t.Errorf("duplicate: %v", err)
	}
}

func TestLoginAndLockout(t *testing.T) {
	ctx := context.Background()
	svc, _, clk := newTestService(t, 1000)
	if _, err := svc.Register(ctx, proto.RegisterRequest{Username: "alice", Password: goodPassword, Bundle: bundle(t)}); err != nil {
		t.Fatal(err)
	}
	resp, err := svc.Login(ctx, proto.LoginRequest{Username: "Alice", Password: goodPassword})
	if err != nil || resp.User.Username != "alice" {
		t.Fatalf("login: %+v %v", resp, err)
	}
	_, errWrong := svc.Login(ctx, proto.LoginRequest{Username: "alice", Password: "wrong password"})
	_, errUnknown := svc.Login(ctx, proto.LoginRequest{Username: "nobody", Password: "wrong password"})
	if !errors.Is(errWrong, proto.ErrUnauthorized) || errWrong.Error() != errUnknown.Error() {
		t.Fatalf("login errors differ: %v / %v", errWrong, errUnknown)
	}
	for i := 0; i < 4; i++ { // one failure already recorded above
		_, _ = svc.Login(ctx, proto.LoginRequest{Username: "alice", Password: "wrong password"})
	}
	_, err = svc.Login(ctx, proto.LoginRequest{Username: "alice", Password: goodPassword})
	var locked *LockedError
	if !errors.As(err, &locked) || !errors.Is(err, proto.ErrRateLimited) || locked.RetryAfter() != time.Minute || locked.Error() == "" {
		t.Fatalf("expected lockout, got %v", err)
	}
	clk.Advance(time.Minute)
	if _, err := svc.Login(ctx, proto.LoginRequest{Username: "alice", Password: goodPassword}); err != nil {
		t.Fatalf("login after lock expiry: %v", err)
	}
}

func TestLoginRehashesStaleHash(t *testing.T) {
	ctx := context.Background()
	svc, st, _ := newTestService(t, 1000)
	if _, err := svc.Register(ctx, proto.RegisterRequest{Username: "alice", Password: goodPassword, Bundle: bundle(t)}); err != nil {
		t.Fatal(err)
	}
	svc.cfg.Hasher.Iterations = 2000
	if _, err := svc.Login(ctx, proto.LoginRequest{Username: "alice", Password: goodPassword}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(st.users["alice"].PasswordHash, "i=2000$") {
		t.Fatalf("hash not upgraded: %s", st.users["alice"].PasswordHash)
	}
}

func TestAuthenticateAndLogout(t *testing.T) {
	ctx := context.Background()
	svc, st, clk := newTestService(t, 1000)
	resp, err := svc.Register(ctx, proto.RegisterRequest{Username: "alice", Password: goodPassword, Bundle: bundle(t)})
	if err != nil {
		t.Fatal(err)
	}
	uid, sid, err := svc.Authenticate(ctx, resp.Token)
	if err != nil || uid != resp.User.ID || sid == "" {
		t.Fatalf("Authenticate = %q %q %v", uid, sid, err)
	}
	clk.Advance(2 * time.Minute)
	if _, _, err := svc.Authenticate(ctx, resp.Token); err != nil {
		t.Fatal(err)
	}
	if got := st.sessions[HashToken(resp.Token)].LastSeenAt; got != clk.Now().UnixMilli() {
		t.Fatalf("last_seen_at not touched: %d", got)
	}
	for _, tok := range []string{"", "nope", "mst_unknown", "mst_" + strings.Repeat("a", 200)} {
		if _, _, err := svc.Authenticate(ctx, tok); !errors.Is(err, proto.ErrUnauthorized) {
			t.Errorf("Authenticate(%.10q) = %v", tok, err)
		}
	}
	if err := svc.Logout(ctx, sid); err != nil {
		t.Fatal(err)
	}
	if _, _, err := svc.Authenticate(ctx, resp.Token); !errors.Is(err, proto.ErrUnauthorized) {
		t.Fatal("token valid after logout")
	}
	resp2, _ := svc.Login(ctx, proto.LoginRequest{Username: "alice", Password: goodPassword})
	clk.Advance(DefaultSessionTTL)
	if _, _, err := svc.Authenticate(ctx, resp2.Token); !errors.Is(err, proto.ErrUnauthorized) {
		t.Fatal("expired token accepted")
	}
}

func TestStoreErrorsPropagate(t *testing.T) {
	ctx := context.Background()
	svc, st, _ := newTestService(t, 1000)
	boom := errors.New("disk on fire")
	st.failNext = boom
	if _, err := svc.Login(ctx, proto.LoginRequest{Username: "alice", Password: goodPassword}); !errors.Is(err, boom) {
		t.Errorf("login store error: %v", err)
	}
	st.failNext = boom
	if _, _, err := svc.Authenticate(ctx, "mst_x"); !errors.Is(err, boom) {
		t.Errorf("authenticate store error: %v", err)
	}
	if _, err := svc.Register(ctx, proto.RegisterRequest{Username: "alice", Password: goodPassword, Bundle: bundle(t)}); err != nil {
		t.Fatal(err)
	}
	st.failNext = nil
	if _, err := svc.Login(ctx, proto.LoginRequest{Username: "alice", Password: goodPassword}); err != nil {
		t.Fatal(err)
	}
}

func TestLockoutPrune(t *testing.T) {
	l := newLockout()
	for i := 0; i < maxTracked; i++ {
		l.fail(strings.Repeat("x", 1)+string(rune('a'+i%26))+strings.Repeat("y", i%7)+time.Duration(i).String(), epoch)
	}
	l.fail("fresh", epoch.Add(failureWindow+time.Second))
	if len(l.entries) != 1 {
		t.Fatalf("entries after prune = %d", len(l.entries))
	}
}
