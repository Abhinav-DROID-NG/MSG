package integration

import (
	"context"
	"crypto/rand"
	"errors"
	"net"
	"net/http"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/Abhinav-DROID-NG/MSG/internal/client/account"
	"github.com/Abhinav-DROID-NG/MSG/internal/client/api"
	"github.com/Abhinav-DROID-NG/MSG/internal/client/contacts"
	"github.com/Abhinav-DROID-NG/MSG/internal/client/keystore"
	"github.com/Abhinav-DROID-NG/MSG/internal/client/localdb"
	"github.com/Abhinav-DROID-NG/MSG/internal/client/messaging"
	"github.com/Abhinav-DROID-NG/MSG/internal/mcrypto"
	"github.com/Abhinav-DROID-NG/MSG/internal/platform/clock"
	"github.com/Abhinav-DROID-NG/MSG/internal/platform/logging"
	"github.com/Abhinav-DROID-NG/MSG/internal/proto"
	"github.com/Abhinav-DROID-NG/MSG/internal/server"
)

const password = "correct horse battery"

// relay runs msgd in-process on a loopback port.
type relay struct {
	url    string
	cancel context.CancelFunc
	done   chan error
	close  func() error
}

func startRelay(t *testing.T) *relay {
	t.Helper()
	db, _, err := server.OpenDB(context.Background(), filepath.Join(t.TempDir(), "msgd.db"))
	if err != nil {
		t.Fatal(err)
	}
	app, err := server.New(server.DefaultConfig(), server.Deps{DB: db, Clock: clock.Real{}, Rand: rand.Reader,
		Logger: logging.Discard(), PasswordIterations: 1000})
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	r := &relay{url: "http://" + ln.Addr().String(), cancel: cancel, done: make(chan error, 1), close: db.Close}
	go func() { r.done <- app.Serve(ctx, ln) }()
	return r
}

func (r *relay) stop(t *testing.T) {
	r.cancel()
	if err := <-r.done; err != nil {
		t.Errorf("relay: %v", err)
	}
	_ = r.close()
}

// device is one user's machine: a data directory and a runtime directory.
type device struct {
	home, run string
	transport *http.Transport
	acct      *account.Service
}

func newDevice(t *testing.T) *device {
	d := &device{home: t.TempDir(), run: filepath.Join(t.TempDir(), "run"), transport: api.NewTransport()}
	clk := clock.Real{}
	d.acct = account.NewService(account.Config{
		Keystore: keystore.NewStore(d.home), Cache: keystore.NewCache(d.run, d.home, clk),
		Clock: clk, Rand: rand.Reader, KDFIterations: 1000,
		NewAPI: func(url, token string) (account.API, error) {
			return api.New(api.Options{ServerURL: url, Token: token, Transport: d.transport})
		},
	})
	return d
}

// session is an unlocked, wired client like the CLI builds.
type session struct {
	acct     *account.Session
	db       *localdb.DB
	contacts *contacts.Service
	msgs     *messaging.Service
}

func (d *device) open(t *testing.T) *session {
	t.Helper()
	s, err := d.acct.Unlock(nil)
	if err != nil {
		t.Fatalf("unlock: %v", err)
	}
	if err := account.RequireLogin(s); err != nil {
		t.Fatal(err)
	}
	p := s.Profile()
	client, err := api.New(api.Options{ServerURL: p.ServerURL, Token: s.Secrets.Token, Transport: d.transport})
	if err != nil {
		t.Fatal(err)
	}
	db, err := localdb.Open(context.Background(), filepath.Join(d.home, localdb.FileName), p.UserID, s.Secrets.LocalKey, rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	id, err := mcrypto.LoadIdentity(s.Secrets.SignSeed, s.Secrets.DHPriv)
	if err != nil {
		t.Fatal(err)
	}
	c := contacts.NewService(client, db, clock.Real{}, p.UserID)
	m := messaging.NewService(messaging.Config{API: client, Peers: c, Store: db, Self: id, SelfID: p.UserID,
		Clock: clock.Real{}, Rand: rand.Reader})
	return &session{acct: s, db: db, contacts: c, msgs: m}
}

func (s *session) close() { _ = s.db.Close(); s.acct.Wipe() }

func texts(msgs []messaging.Message) []string {
	var out []string
	for _, m := range msgs {
		out = append(out, m.Text)
	}
	return out
}

func TestAliceAndBob(t *testing.T) {
	ctx := context.Background()
	base := runtime.NumGoroutine()
	r := startRelay(t)
	aliceDev, bobDev := newDevice(t), newDevice(t)

	// 1. Accounts.
	if _, err := aliceDev.acct.Register(ctx, r.url, "alice", password); err != nil {
		t.Fatal(err)
	}
	if _, err := bobDev.acct.Register(ctx, r.url, "bob", password); err != nil {
		t.Fatal(err)
	}
	alice, bob := aliceDev.open(t), bobDev.open(t)

	// 2. Contacts: find shows a fingerprint; add.
	found, err := alice.contacts.Find(ctx, "bob")
	if err != nil || mcrypto.Fingerprint(found.Bundle) == "" {
		t.Fatalf("find: %v", err)
	}
	if _, err := alice.msgs.Send(ctx, "bob", "too early"); !errors.Is(err, contacts.ErrNotContact) {
		t.Fatalf("send before add: %v", err)
	}
	if _, err := alice.contacts.Add(ctx, "bob"); err != nil {
		t.Fatal(err)
	}
	list, err := alice.contacts.List(ctx)
	if err != nil || len(list) != 1 || list[0].Username != "bob" {
		t.Fatalf("contacts: %+v %v", list, err)
	}

	// 3+4. Alice sends while Bob is offline (not polling).
	for _, txt := range []string{"hi bob", "are you there?"} {
		if _, err := alice.msgs.Send(ctx, "bob", txt); err != nil {
			t.Fatal(err)
		}
	}
	// Bob comes online and receives them; he can reply after adding Alice.
	got, warns, err := bob.msgs.Receive(ctx, 0)
	if err != nil || len(warns) != 0 || len(got) != 2 || got[0].Text != "hi bob" || got[0].Peer != "alice" {
		t.Fatalf("bob receive: %+v %v %v", got, warns, err)
	}
	if _, err := bob.contacts.Add(ctx, "alice"); err != nil {
		t.Fatal(err)
	}
	// Live delivery: Alice long-polls, Bob's reply wakes her.
	type res struct {
		msgs []messaging.Message
		err  error
	}
	polled := make(chan res, 1)
	go func() {
		m, _, err := alice.msgs.Receive(ctx, 25*time.Second)
		polled <- res{m, err}
	}()
	time.Sleep(200 * time.Millisecond)
	if _, err := bob.msgs.Send(ctx, "alice", "yes, here"); err != nil {
		t.Fatal(err)
	}
	select {
	case p := <-polled:
		if p.err != nil || len(p.msgs) != 1 || p.msgs[0].Text != "yes, here" {
			t.Fatalf("alice live receive: %+v %v", p.msgs, p.err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("long-poll not woken by reply")
	}

	// 5. History on both sides.
	want := []string{"hi bob", "are you there?", "yes, here"}
	for _, s := range []*session{alice, bob} {
		peer := "bob"
		if s == bob {
			peer = "alice"
		}
		h, err := s.msgs.History(ctx, peer, 50)
		if err != nil || len(h) != 3 || texts(h)[0] != want[0] || texts(h)[2] != want[2] {
			t.Fatalf("history: %v %v", texts(h), err)
		}
	}

	aliceToken := alice.acct.Secrets.Token
	// 6. Logout: token revoked, cache removed, keystore and history kept.
	for _, pair := range []struct {
		d *device
		s *session
	}{{aliceDev, alice}, {bobDev, bob}} {
		if err := pair.d.acct.Logout(ctx, pair.s.acct); err != nil {
			t.Fatal(err)
		}
		pair.s.close()
		if _, err := pair.d.acct.Unlock(nil); !errors.Is(err, keystore.ErrLocked) {
			t.Fatalf("unlock after logout: %v", err)
		}
	}
	// The revoked token no longer works.
	stale, _ := api.New(api.Options{ServerURL: r.url, Token: aliceToken, Transport: aliceDev.transport})
	if _, err := stale.Contacts(ctx); !errors.Is(err, proto.ErrUnauthorized) {
		t.Fatalf("revoked token: %v", err)
	}

	// Restart the client (every session above is closed): log in again and
	// read the history back from disk.
	if _, err := aliceDev.acct.Login(ctx, "", "alice", password); err != nil {
		t.Fatal(err)
	}
	alice = aliceDev.open(t)
	h, err := alice.msgs.History(ctx, "bob", 50)
	if err != nil || len(h) != 3 {
		t.Fatalf("history after re-login: %v %v", texts(h), err)
	}
	if _, err := alice.msgs.Send(ctx, "bob", "back again"); err != nil {
		t.Fatalf("send after re-login: %v", err)
	}
	alice.close()

	r.stop(t)
	aliceDev.transport.CloseIdleConnections()
	bobDev.transport.CloseIdleConnections()
	deadline := time.Now().Add(10 * time.Second)
	for runtime.NumGoroutine() > base {
		if time.Now().After(deadline) {
			t.Fatalf("goroutines: %d > baseline %d", runtime.NumGoroutine(), base)
		}
		time.Sleep(10 * time.Millisecond)
	}
}
