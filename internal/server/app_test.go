package server

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/Abhinav-DROID-NG/MSG/internal/mcrypto"
	"github.com/Abhinav-DROID-NG/MSG/internal/platform/clock"
	"github.com/Abhinav-DROID-NG/MSG/internal/platform/logging"
	"github.com/Abhinav-DROID-NG/MSG/internal/proto"
)

var epoch = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

type testServer struct {
	db     interface{ Close() error }
	url    string
	app    *App
	clk    *clock.Fake
	client *http.Client
	cancel context.CancelFunc
	done   chan error
}

// startServer runs a full relay with App.Serve on a random loopback port.
func startServer(t *testing.T) *testServer {
	t.Helper()
	db, _, err := OpenDB(context.Background(), filepath.Join(t.TempDir(), "msgd.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	clk := clock.NewFake(epoch)
	cfg := DefaultConfig()
	app, err := New(cfg, Deps{DB: db, Clock: clk, Rand: rand.Reader, Logger: logging.Discard(), PasswordIterations: 1000})
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	ts := &testServer{
		db: db, url: "http://" + ln.Addr().String(), app: app, clk: clk, cancel: cancel, done: make(chan error, 1),
		client: &http.Client{Transport: &http.Transport{DisableKeepAlives: true}, Timeout: 30 * time.Second},
	}
	go func() { ts.done <- app.Serve(ctx, ln) }()
	t.Cleanup(ts.stop)
	return ts
}

func (ts *testServer) stop() {
	ts.cancel()
	<-ts.done
	ts.done <- nil // allow repeated stop calls
}

type user struct {
	id    *mcrypto.Identity
	uid   string
	name  string
	token string
}

func (ts *testServer) call(t *testing.T, method, path, token string, body any) (int, []byte) {
	t.Helper()
	var r io.Reader
	switch b := body.(type) {
	case nil:
	case []byte:
		r = bytes.NewReader(b)
	default:
		data, _ := json.Marshal(b)
		r = bytes.NewReader(data)
	}
	req, _ := http.NewRequest(method, ts.url+path, r)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := ts.client.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	defer resp.Body.Close()
	out, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, out
}

func (ts *testServer) register(t *testing.T, name string) *user {
	t.Helper()
	id, _ := mcrypto.NewIdentity(rand.Reader)
	code, body := ts.call(t, "POST", "/v1/register", "", proto.RegisterRequest{Username: name, Password: "correct horse battery", Bundle: id.Bundle()})
	if code != 201 {
		t.Fatalf("register %s: %d %s", name, code, body)
	}
	var resp proto.AuthResponse
	_ = json.Unmarshal(body, &resp)
	return &user{id: id, uid: resp.User.ID, name: name, token: resp.Token}
}

func (ts *testServer) envelope(t *testing.T, from, to *user, text string) ([]byte, string) {
	t.Helper()
	keys, err := mcrypto.VerifyBundle(to.id.Bundle())
	if err != nil {
		t.Fatal(err)
	}
	payload, _ := proto.EncodeText(text)
	mid, _ := proto.NewID(rand.Reader)
	env, err := mcrypto.Seal(rand.Reader, from.id, from.uid, mcrypto.Peer{ID: to.uid, Keys: keys}, mid, ts.clk.Now().UnixMilli(), payload)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := env.Encode()
	return b, mid
}

func TestRelayEndToEnd(t *testing.T) {
	ts := startServer(t)
	alice, bob := ts.register(t, "alice"), ts.register(t, "bob")
	carol := ts.register(t, "carol")

	if code, _ := ts.call(t, "POST", "/v1/register", "", proto.RegisterRequest{Username: "ALICE", Password: "correct horse battery", Bundle: alice.id.Bundle()}); code != 409 {
		t.Fatalf("duplicate username: %d", code)
	}
	if code, _ := ts.call(t, "GET", "/healthz", "", nil); code != 200 {
		t.Fatalf("healthz: %d", code)
	}
	// Find and add.
	code, body := ts.call(t, "GET", "/v1/users/bob", alice.token, nil)
	var found proto.PublicUser
	_ = json.Unmarshal(body, &found)
	if code != 200 || found.ID != bob.uid || mcrypto.Fingerprint(found.Bundle) != mcrypto.Fingerprint(bob.id.Bundle()) {
		t.Fatalf("find: %d %s", code, body)
	}
	for i := 0; i < 2; i++ {
		if code, _ := ts.call(t, "PUT", "/v1/contacts/bob", alice.token, nil); code != 200 {
			t.Fatalf("add contact: %d", code)
		}
	}
	code, body = ts.call(t, "GET", "/v1/contacts", alice.token, nil)
	if code != 200 || strings.Count(string(body), `"username"`) != 1 {
		t.Fatalf("contacts: %d %s", code, body)
	}
	// Sending needs the recipient in the sender's contacts.
	toCarol, _ := ts.envelope(t, alice, carol, "hi carol")
	if code, _ := ts.call(t, "POST", "/v1/messages", alice.token, toCarol); code != 403 {
		t.Fatalf("send to non-contact: %d", code)
	}
	// Bob long-polls; Alice's message wakes him.
	type result struct {
		code int
		body []byte
	}
	polled := make(chan result, 1)
	go func() {
		c, b := ts.call(t, "GET", "/v1/inbox?wait=25", bob.token, nil)
		polled <- result{c, b}
	}()
	waitFor(t, func() bool { return ts.app.messaging != nil && ts.clk.Waiters() >= 2 }) // janitor ticker + poll timer
	raw, mid := ts.envelope(t, alice, bob, "hello bob")
	if code, body := ts.call(t, "POST", "/v1/messages", alice.token, raw); code != 202 {
		t.Fatalf("send: %d %s", code, body)
	}
	if code, body := ts.call(t, "POST", "/v1/messages", alice.token, raw); code != 200 || !strings.Contains(string(body), "duplicate") {
		t.Fatalf("resend: %d %s", code, body)
	}
	var r result
	select {
	case r = <-polled:
	case <-time.After(10 * time.Second):
		t.Fatal("long-poll not woken")
	}
	var inbox proto.InboxResponse
	if err := json.Unmarshal(r.body, &inbox); err != nil || r.code != 200 || len(inbox.Messages) != 1 {
		t.Fatalf("inbox: %d %s", r.code, r.body)
	}
	it := inbox.Messages[0]
	env, err := proto.DecodeEnvelope(it.Envelope)
	if err != nil || it.FromUsername != "alice" {
		t.Fatalf("envelope: %v", err)
	}
	aliceKeys, _ := mcrypto.VerifyBundle(alice.id.Bundle())
	pt, err := mcrypto.Open(bob.id, bob.uid, mcrypto.Peer{ID: alice.uid, Keys: aliceKeys}, env)
	if err != nil {
		t.Fatal(err)
	}
	if _, text, _ := proto.DecodePayload(pt); text != "hello bob" {
		t.Fatalf("text = %q", text)
	}
	if code, body := ts.call(t, "POST", "/v1/inbox/ack", bob.token, proto.AckRequest{MessageIDs: []string{mid}}); code != 200 || !strings.Contains(string(body), `"acked":1`) {
		t.Fatalf("ack: %d %s", code, body)
	}
	if _, body := ts.call(t, "GET", "/v1/inbox?wait=0", bob.token, nil); !strings.Contains(string(body), `"messages":[]`) {
		t.Fatalf("inbox after ack: %s", body)
	}
	// Logout revokes only that session.
	if code, _ := ts.call(t, "POST", "/v1/logout", bob.token, nil); code != 204 {
		t.Fatalf("logout: %d", code)
	}
	if code, _ := ts.call(t, "GET", "/v1/contacts", bob.token, nil); code != 401 {
		t.Fatalf("token after logout: %d", code)
	}
	if code, _ := ts.call(t, "GET", "/v1/contacts", alice.token, nil); code != 200 {
		t.Fatalf("other session affected: %d", code)
	}
}

func TestLoginLockoutAndRateLimit(t *testing.T) {
	ts := startServer(t)
	ts.register(t, "alice")
	login := func(pw string) int {
		code, _ := ts.call(t, "POST", "/v1/login", "", proto.LoginRequest{Username: "alice", Password: pw})
		return code
	}
	if code := login("correct horse battery"); code != 200 {
		t.Fatalf("login: %d", code)
	}
	for i := 0; i < 5; i++ {
		if code := login("wrong password!"); code != 401 {
			t.Fatalf("bad login %d: %d", i, code)
		}
	}
	if code := login("correct horse battery"); code != 429 {
		t.Fatalf("locked login: %d", code)
	}
	ts.clk.Advance(time.Minute)
	if code := login("correct horse battery"); code != 200 {
		t.Fatalf("login after lock: %d", code)
	}
	// 1 register + 8 logins so far; the burst is authBurst per IP.
	limited := false
	for i := 0; i < authBurst; i++ {
		if code, _ := ts.call(t, "POST", "/v1/login", "", []byte(`{}`)); code == 429 {
			limited = true
			break
		}
	}
	if !limited {
		t.Fatal("rate limit never triggered")
	}
}

func TestShutdownWakesLongPollAndLeaksNothing(t *testing.T) {
	base := runtime.NumGoroutine()
	ts := startServer(t)
	bob := ts.register(t, "bob")
	done := make(chan int, 1)
	go func() {
		code, _ := ts.call(t, "GET", "/v1/inbox?wait=30", bob.token, nil)
		done <- code
	}()
	waitFor(t, func() bool { return ts.clk.Waiters() >= 2 })
	start := time.Now()
	ts.stop()
	select {
	case code := <-done:
		if code != 200 {
			t.Fatalf("long-poll during shutdown: %d", code)
		}
	case <-time.After(ShutdownTimeout):
		t.Fatal("long-poll not released by shutdown")
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Fatalf("shutdown took %v", d)
	}
	ts.client.CloseIdleConnections()
	_ = ts.db.Close()
	waitFor(t, func() bool { return runtime.NumGoroutine() <= base })
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("condition not met (goroutines=%d)", runtime.NumGoroutine())
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestServeListenerError(t *testing.T) {
	db, _, err := OpenDB(context.Background(), filepath.Join(t.TempDir(), "msgd.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	app, err := New(DefaultConfig(), Deps{DB: db, Clock: clock.NewFake(epoch), Rand: rand.Reader, Logger: logging.Discard(), PasswordIterations: 1000})
	if err != nil {
		t.Fatal(err)
	}
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	_ = ln.Close()
	if err := app.Serve(context.Background(), ln); err == nil {
		t.Fatal("Serve on closed listener succeeded")
	}
}

func TestNewFailsWithoutEntropy(t *testing.T) {
	_, err := New(DefaultConfig(), Deps{Clock: clock.NewFake(epoch), Rand: bytes.NewReader(nil), Logger: logging.Discard()})
	if err == nil {
		t.Fatal("New succeeded without entropy")
	}
}

func TestRunAndMigrate(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "msgd.db")
	applied, ver, err := MigrateDB(context.Background(), path)
	if err != nil || applied != 1 || ver != 1 {
		t.Fatalf("MigrateDB = %d %d %v", applied, ver, err)
	}
	if applied, _, _ := MigrateDB(context.Background(), path); applied != 0 {
		t.Fatal("second migrate applied again")
	}
	if _, _, err := MigrateDB(context.Background(), filepath.Join(dir, "missing", "x.db")); err == nil {
		t.Fatal("migrate in missing dir succeeded")
	}
	cfg := DefaultConfig()
	cfg.DBPath = path
	cfg.Listen = "127.0.0.1:0"
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- Run(ctx, cfg, logging.Discard()) }()
	time.Sleep(100 * time.Millisecond)
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("Run: %v", err)
	}
	cfg.Listen = "256.0.0.1:1"
	if err := Run(context.Background(), cfg, logging.Discard()); err == nil {
		t.Fatal("Run with bad listen address succeeded")
	}
	cfg.DBPath = dir // a directory, not a database
	if err := Run(context.Background(), cfg, logging.Discard()); err == nil {
		t.Fatal("Run with bad database succeeded")
	}
}

func TestLoadConfig(t *testing.T) {
	env := map[string]string{
		"MSGD_LISTEN": "0.0.0.0:9000", "MSGD_DB": "/var/lib/msgd/msgd.db", "MSGD_SESSION_TTL": "48h",
		"MSGD_LOG_FORMAT": "json", "MSGD_TLS_CERT": "/c.pem", "MSGD_TLS_KEY": "/k.pem",
	}
	getenv := func(k string) string { return env[k] }
	cfg, err := LoadConfig([]string{"-listen", "127.0.0.1:9001"}, getenv, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Listen != "127.0.0.1:9001" || cfg.DBPath != "/var/lib/msgd/msgd.db" || cfg.SessionTTL != 48*time.Hour || !cfg.TLS() {
		t.Fatalf("cfg = %+v", cfg)
	}
	if s := cfg.String(); strings.Contains(s, "/k.pem") || !strings.Contains(s, "tls_key=set") {
		t.Fatalf("String leaks key path: %s", s)
	}
	if s := DefaultConfig().String(); !strings.Contains(s, "tls_key=unset") {
		t.Fatalf("String = %s", s)
	}
	bad := [][]string{
		{"-listen", "nohost"}, {"-db", ""}, {"-tls-cert", "x"}, {"-session-ttl", "1s"},
		{"-log-level", "loud"}, {"-log-format", "xml"}, {"extra"}, {"-unknown"},
	}
	for _, args := range bad {
		if _, err := LoadConfig(args, func(string) string { return "" }, io.Discard); err == nil {
			t.Errorf("LoadConfig(%v) accepted", args)
		}
	}
	if _, err := LoadConfig(nil, func(k string) string {
		if k == "MSGD_SESSION_TTL" {
			return "soon"
		}
		return ""
	}, io.Discard); err == nil {
		t.Error("bad MSGD_SESSION_TTL accepted")
	}
}

func TestHandlerDirect(t *testing.T) {
	db, _, err := OpenDB(context.Background(), filepath.Join(t.TempDir(), "msgd.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	app, err := New(DefaultConfig(), Deps{DB: db, Clock: clock.NewFake(epoch), Rand: rand.Reader, Logger: logging.Discard(), PasswordIterations: 1000})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	srv := &http.Server{Handler: app.Handler()}
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	go func() { _ = srv.Serve(ln) }()
	defer srv.Close()
	resp, err := http.Get(fmt.Sprintf("http://%s/healthz", ln.Addr()))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("healthz = %d", resp.StatusCode)
	}
}
