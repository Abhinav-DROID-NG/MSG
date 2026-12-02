package account

import (
	"context"
	"crypto/rand"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Abhinav-DROID-NG/MSG/internal/client/keystore"
	"github.com/Abhinav-DROID-NG/MSG/internal/mcrypto"
	"github.com/Abhinav-DROID-NG/MSG/internal/platform/clock"
	"github.com/Abhinav-DROID-NG/MSG/internal/proto"
)

const (
	server   = "http://127.0.0.1:8080"
	password = "correct horse battery"
	userID   = "0123456789abcdef0123456789abcdef"
)

type fakeAPI struct {
	url         string
	token       string
	registerErr error
	loginErr    error
	logoutErr   error
	loginUserID string
	logouts     int
	registered  proto.RegisterRequest
}

func (f *fakeAPI) ServerURL() string { return f.url }

func (f *fakeAPI) Register(_ context.Context, req proto.RegisterRequest) (proto.AuthResponse, error) {
	f.registered = req
	if f.registerErr != nil {
		return proto.AuthResponse{}, f.registerErr
	}
	return proto.AuthResponse{Token: "mst_reg", User: proto.User{ID: userID, Username: req.Username}}, nil
}

func (f *fakeAPI) Login(_ context.Context, req proto.LoginRequest) (proto.AuthResponse, error) {
	if f.loginErr != nil {
		return proto.AuthResponse{}, f.loginErr
	}
	id := userID
	if f.loginUserID != "" {
		id = f.loginUserID
	}
	return proto.AuthResponse{Token: "mst_login", User: proto.User{ID: id, Username: req.Username}}, nil
}

func (f *fakeAPI) Logout(context.Context) error { f.logouts++; return f.logoutErr }

type fixture struct {
	svc   *Service
	api   *fakeAPI
	ks    *keystore.Store
	cache *keystore.Cache
	clk   *clock.Fake
	home  string
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	home := t.TempDir()
	clk := clock.NewFake(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
	f := &fixture{api: &fakeAPI{url: server}, ks: keystore.NewStore(home), clk: clk, home: home,
		cache: keystore.NewCache(filepath.Join(t.TempDir(), "run"), home, clk)}
	f.svc = NewService(Config{
		Keystore: f.ks, Cache: f.cache, Clock: clk, Rand: rand.Reader, KDFIterations: 1000,
		NewAPI: func(url, token string) (API, error) {
			if strings.HasPrefix(url, "bad") {
				return nil, proto.ErrInvalid
			}
			f.api.url = strings.TrimSuffix(url, "/")
			f.api.token = token
			return f.api, nil
		},
	})
	return f
}

func TestRegisterCreatesKeystoreAndCache(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	p, err := f.svc.Register(ctx, server, "Alice", password)
	if err != nil {
		t.Fatal(err)
	}
	if p.Username != "alice" || p.UserID != userID || p.ServerURL != server {
		t.Fatalf("profile = %+v", p)
	}
	if _, err := mcrypto.VerifyBundle(f.api.registered.Bundle); err != nil {
		t.Fatalf("registered bundle invalid: %v", err)
	}
	sess, err := f.svc.Unlock(nil) // from the cache, no prompt
	if err != nil || sess.Secrets.Token != "mst_reg" || len(sess.Secrets.LocalKey) != 32 || sess.Profile().UserID != userID {
		t.Fatalf("Unlock = %+v %v", sess, err)
	}
	if _, err := f.svc.Register(ctx, server, "alice", password); !errors.Is(err, ErrKeystoreExists) {
		t.Fatalf("second register: %v", err)
	}
	data, _ := os.ReadFile(f.ks.Path())
	if strings.Contains(string(data), "mst_reg") {
		t.Fatal("token stored in the clear")
	}
}

func TestRegisterFailures(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	for _, c := range []struct{ user, pw string }{{"x", password}, {"alice", "short"}} {
		if _, err := f.svc.Register(ctx, server, c.user, c.pw); !errors.Is(err, proto.ErrInvalid) {
			t.Errorf("Register(%q,%q) = %v", c.user, c.pw, err)
		}
	}
	if _, err := f.svc.Register(ctx, "bad://", "alice", password); !errors.Is(err, proto.ErrInvalid) {
		t.Errorf("bad URL: %v", err)
	}
	f.api.registerErr = proto.ErrConflict
	if _, err := f.svc.Register(ctx, server, "alice", password); !errors.Is(err, proto.ErrConflict) {
		t.Fatalf("server conflict: %v", err)
	}
	if f.ks.Exists() {
		t.Fatal("failed registration left a keystore")
	}
}

func TestLoginFlows(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	if _, err := f.svc.Login(ctx, server, "alice", password); !errors.Is(err, keystore.ErrNoKeystore) || !strings.Contains(err.Error(), "single-device") {
		t.Fatalf("login without keystore: %v", err)
	}
	if _, err := f.svc.Register(ctx, server, "alice", password); err != nil {
		t.Fatal(err)
	}
	_ = f.cache.Delete()
	if _, err := f.svc.Login(ctx, "", "bob", password); !errors.Is(err, proto.ErrInvalid) {
		t.Fatalf("other username: %v", err)
	}
	if _, err := f.svc.Login(ctx, "http://127.0.0.2:9", "alice", password); !errors.Is(err, proto.ErrInvalid) {
		t.Fatalf("other server: %v", err)
	}
	if _, err := f.svc.Login(ctx, "bad", "alice", password); !errors.Is(err, proto.ErrInvalid) {
		t.Fatalf("bad server: %v", err)
	}
	if _, err := f.svc.Login(ctx, "", "alice", "wrong password!"); !errors.Is(err, mcrypto.ErrWrongPassword) {
		t.Fatalf("wrong password: %v", err)
	}
	f.api.loginErr = proto.ErrUnauthorized
	if _, err := f.svc.Login(ctx, "", "alice", password); !errors.Is(err, proto.ErrUnauthorized) {
		t.Fatalf("server rejects: %v", err)
	}
	f.api.loginErr = nil
	f.api.loginUserID = strings.Repeat("f", 32)
	if _, err := f.svc.Login(ctx, "", "alice", password); !errors.Is(err, proto.ErrInternal) {
		t.Fatalf("different account: %v", err)
	}
	f.api.loginUserID = ""
	if _, err := f.svc.Login(ctx, server+"/", "ALICE", password); err != nil {
		t.Fatal(err)
	}
	sess, err := f.svc.Unlock(nil)
	if err != nil || sess.Secrets.Token != "mst_login" {
		t.Fatalf("token after login = %+v %v", sess, err)
	}
}

func TestUnlockPromptsAndRejectsStaleCache(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	if _, err := f.svc.Unlock(nil); !errors.Is(err, keystore.ErrNoKeystore) {
		t.Fatalf("no keystore: %v", err)
	}
	if _, err := f.svc.Register(ctx, server, "alice", password); err != nil {
		t.Fatal(err)
	}
	f.clk.Advance(keystore.CacheTTL)
	if _, err := f.svc.Unlock(nil); !errors.Is(err, keystore.ErrLocked) {
		t.Fatalf("expired cache: %v", err)
	}
	prompts := 0
	ask := func(pw string) func() (string, error) {
		return func() (string, error) { prompts++; return pw, nil }
	}
	if _, err := f.svc.Unlock(ask("wrong password!")); !errors.Is(err, mcrypto.ErrWrongPassword) {
		t.Fatalf("wrong password: %v", err)
	}
	boom := errors.New("no tty")
	if _, err := f.svc.Unlock(func() (string, error) { return "", boom }); !errors.Is(err, boom) {
		t.Fatalf("prompt error: %v", err)
	}
	if _, err := f.svc.Unlock(ask(password)); err != nil || prompts != 2 {
		t.Fatalf("unlock with password: %v prompts=%d", err, prompts)
	}
	if _, err := f.svc.Unlock(nil); err != nil {
		t.Fatalf("cache not refreshed: %v", err)
	}
	// A cached key that no longer opens the keystore is discarded.
	if err := f.cache.Put(make([]byte, 32)); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.Unlock(nil); !errors.Is(err, keystore.ErrLocked) {
		t.Fatalf("stale cache: %v", err)
	}
}

func TestLogout(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	if _, err := f.svc.Register(ctx, server, "alice", password); err != nil {
		t.Fatal(err)
	}
	sess, _ := f.svc.Unlock(nil)
	if err := RequireLogin(sess); err != nil {
		t.Fatal(err)
	}
	f.api.logoutErr = proto.ErrUnreachable
	if err := f.svc.Logout(ctx, sess); !errors.Is(err, proto.ErrUnreachable) {
		t.Fatalf("unreachable logout: %v", err)
	}
	f.api.logoutErr = proto.ErrUnauthorized // already invalid: fine
	if err := f.svc.Logout(ctx, sess); err != nil {
		t.Fatal(err)
	}
	if f.api.token != "mst_reg" {
		t.Fatalf("logout sent token %q", f.api.token)
	}
	if _, err := f.svc.Unlock(nil); !errors.Is(err, keystore.ErrLocked) {
		t.Fatalf("cache survived logout: %v", err)
	}
	sess, err := f.svc.Unlock(func() (string, error) { return password, nil })
	if err != nil || !errors.Is(RequireLogin(sess), ErrNotLoggedIn) {
		t.Fatalf("token survived logout: %+v %v", sess.Secrets, err)
	}
	calls := f.api.logouts
	if err := f.svc.Logout(ctx, sess); err != nil || f.api.logouts != calls {
		t.Fatalf("second logout: %v (server called again: %v)", err, f.api.logouts != calls)
	}
	if !f.ks.Exists() {
		t.Fatal("logout removed the keystore")
	}
	sess.Wipe()
	if sess.Secrets.Token != "" || sess.Key[0] != 0 {
		t.Fatal("Wipe incomplete")
	}
}
