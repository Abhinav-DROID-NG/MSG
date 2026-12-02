package messaging

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Abhinav-DROID-NG/MSG/internal/platform/clock"
	"github.com/Abhinav-DROID-NG/MSG/internal/platform/logging"
	"github.com/Abhinav-DROID-NG/MSG/internal/platform/sqlite"
	"github.com/Abhinav-DROID-NG/MSG/internal/proto"
	"github.com/Abhinav-DROID-NG/MSG/internal/server/httpx"
	"github.com/Abhinav-DROID-NG/MSG/internal/server/migrations"
)

var (
	epoch = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	alice = strings.Repeat("a", 32)
	bob   = strings.Repeat("b", 32)
	carol = strings.Repeat("c", 32)
)

func openDB(t *testing.T) *sqlite.Pair {
	t.Helper()
	ctx := context.Background()
	p, err := sqlite.Open(ctx, sqlite.Options{Path: filepath.Join(t.TempDir(), "msgd.db")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.Close() })
	if _, err := sqlite.Migrate(ctx, p, migrations.FS()); err != nil {
		t.Fatal(err)
	}
	for id, name := range map[string]string{alice: "alice", bob: "bob", carol: "carol"} {
		if _, err := p.W.Exec(`INSERT INTO users VALUES (?, ?, 'h', x'01', x'02', x'03', 1)`, id, name); err != nil {
			t.Fatal(err)
		}
	}
	// alice and bob are mutual contacts; carol has nobody.
	if _, err := p.W.Exec(`INSERT INTO contacts VALUES (?, ?, 1), (?, ?, 1)`, alice, bob, bob, alice); err != nil {
		t.Fatal(err)
	}
	return p
}

func envelope(t *testing.T, from, to string) ([]byte, string) {
	t.Helper()
	mid, _ := proto.NewID(rand.Reader)
	e := proto.Envelope{V: 1, MID: mid, From: from, To: to, TS: 1, EPK: make([]byte, 32), N: make([]byte, 12),
		CT: make([]byte, 256+16), Sig: make([]byte, 64)}
	b, err := e.Encode()
	if err != nil {
		t.Fatal(err)
	}
	return b, mid
}

type fixture struct {
	svc *Service
	clk *clock.Fake
	n   *Notifier
	db  *sqlite.Pair
}

func newFixture(t *testing.T) fixture {
	db := openDB(t)
	clk := clock.NewFake(epoch)
	n := NewNotifier()
	return fixture{svc: NewService(NewSQLStore(db), n, clk), clk: clk, n: n, db: db}
}

func TestSendRules(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	raw, _ := envelope(t, alice, bob)
	if r, err := f.svc.Send(ctx, alice, raw); err != nil || r != proto.ResultQueued {
		t.Fatalf("send = %q %v", r, err)
	}
	if r, err := f.svc.Send(ctx, alice, raw); err != nil || r != proto.ResultDuplicate {
		t.Fatalf("resend = %q %v", r, err)
	}
	var n int
	_ = f.db.R.QueryRow("SELECT COUNT(*) FROM queue").Scan(&n)
	if n != 1 {
		t.Fatalf("queue rows = %d", n)
	}
	toCarol, _ := envelope(t, alice, carol)
	if _, err := f.svc.Send(ctx, alice, toCarol); !errors.Is(err, proto.ErrForbidden) {
		t.Fatalf("send to non-contact: %v", err)
	}
	if _, err := f.svc.Send(ctx, bob, raw); !errors.Is(err, proto.ErrForbidden) {
		t.Fatalf("spoofed from: %v", err)
	}
	if _, err := f.svc.Send(ctx, alice, []byte(`{"v":1}`)); !errors.Is(err, proto.ErrInvalid) {
		t.Fatalf("malformed envelope: %v", err)
	}
}

func TestInboxAckAndExpiry(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	var mids []string
	for i := 0; i < 3; i++ {
		raw, mid := envelope(t, alice, bob)
		if _, err := f.svc.Send(ctx, alice, raw); err != nil {
			t.Fatal(err)
		}
		mids = append(mids, mid)
	}
	items, err := f.svc.Inbox(ctx, bob, 0, 2)
	if err != nil || len(items) != 2 || items[0].Seq >= items[1].Seq || items[0].FromUsername != "alice" {
		t.Fatalf("inbox = %+v, %v", items, err)
	}
	var env proto.Envelope
	if err := json.Unmarshal(items[0].Envelope, &env); err != nil || env.MID != mids[0] {
		t.Fatalf("envelope not returned intact: %v", err)
	}
	if n, err := f.svc.Ack(ctx, bob, mids[:2]); err != nil || n != 2 {
		t.Fatalf("ack = %d %v", n, err)
	}
	if n, _ := f.svc.Ack(ctx, alice, mids[2:]); n != 0 {
		t.Fatal("acked someone else's message")
	}
	if n, _ := f.svc.Ack(ctx, bob, nil); n != 0 {
		t.Fatal("empty ack deleted rows")
	}
	if _, err := f.svc.Ack(ctx, bob, []string{"bad"}); !errors.Is(err, proto.ErrInvalid) {
		t.Fatalf("bad id: %v", err)
	}
	if _, err := f.svc.Ack(ctx, bob, make([]string, proto.MaxAckIDs+1)); !errors.Is(err, proto.ErrInvalid) {
		t.Fatalf("too many ids: %v", err)
	}
	items, _ = f.svc.Inbox(ctx, bob, 0, 0)
	if len(items) != 1 || items[0].Envelope == nil {
		t.Fatalf("remaining = %d", len(items))
	}
	f.clk.Advance(proto.MessageRetention)
	if items, _ := f.svc.Inbox(ctx, bob, 0, 10); len(items) != 0 {
		t.Fatal("expired message delivered")
	}
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatal("condition not met in time")
		}
		time.Sleep(time.Millisecond)
	}
}

type inboxResult struct {
	items []proto.InboxItem
	err   error
}

func startInbox(ctx context.Context, f fixture, user string, wait time.Duration) chan inboxResult {
	out := make(chan inboxResult, 1)
	go func() {
		items, err := f.svc.Inbox(ctx, user, wait, 10)
		out <- inboxResult{items, err}
	}()
	return out
}

func TestLongPollWakesOnMessage(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	res := startInbox(ctx, f, bob, 25*time.Second)
	waitFor(t, func() bool { return f.n.Waiting() == 1 })
	raw, mid := envelope(t, alice, bob)
	if _, err := f.svc.Send(ctx, alice, raw); err != nil {
		t.Fatal(err)
	}
	select {
	case r := <-res:
		if r.err != nil || len(r.items) != 1 {
			t.Fatalf("woken inbox = %+v", r)
		}
		var env proto.Envelope
		_ = json.Unmarshal(r.items[0].Envelope, &env)
		if env.MID != mid {
			t.Fatal("wrong message")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("long poll not woken")
	}
	waitFor(t, func() bool { return f.n.Waiting() == 0 && f.clk.Waiters() == 0 })
}

func TestLongPollTimesOut(t *testing.T) {
	f := newFixture(t)
	res := startInbox(context.Background(), f, bob, 25*time.Second)
	waitFor(t, func() bool { return f.n.Waiting() == 1 && f.clk.Waiters() == 1 })
	f.clk.Advance(25 * time.Second)
	select {
	case r := <-res:
		if r.err != nil || len(r.items) != 0 {
			t.Fatalf("timeout result = %+v", r)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("long poll did not time out")
	}
	waitFor(t, func() bool { return f.n.Waiting() == 0 })
}

func TestLongPollCancelAndShutdown(t *testing.T) {
	f := newFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	res := startInbox(ctx, f, bob, 25*time.Second)
	res2 := startInbox(context.Background(), f, alice, 25*time.Second)
	waitFor(t, func() bool { return f.n.Waiting() == 2 })
	cancel()
	if r := <-res; !errors.Is(r.err, context.Canceled) {
		t.Fatalf("cancelled poll = %+v", r)
	}
	f.svc.Close()
	f.svc.Close() // idempotent
	if r := <-res2; r.err != nil || len(r.items) != 0 {
		t.Fatalf("shutdown poll = %+v", r)
	}
	waitFor(t, func() bool { return f.n.Waiting() == 0 })
}

func TestNotifierManyWaiters(t *testing.T) {
	n := NewNotifier()
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		ch, release := n.Subscribe("u")
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-ch
			release()
			release() // idempotent
		}()
	}
	if n.Waiting() != 1 {
		t.Fatalf("waiting = %d", n.Waiting())
	}
	n.Notify("u")
	n.Notify("nobody")
	wg.Wait()
	if n.Waiting() != 0 {
		t.Fatalf("waiters leaked: %d", n.Waiting())
	}
	// A waiter released after its channel was replaced must not remove the
	// new entry.
	_, oldRelease := n.Subscribe("u")
	n.Notify("u")
	_, newRelease := n.Subscribe("u")
	oldRelease()
	if n.Waiting() != 1 {
		t.Fatal("stale release removed a live waiter")
	}
	newRelease()
}

type errStore struct{ Store }

func (errStore) IsContact(context.Context, string, string) (bool, error) {
	return false, errors.New("db down")
}
func (errStore) Pending(context.Context, string, int64, int) ([]proto.InboxItem, error) {
	return nil, errors.New("db down")
}

func TestStoreErrors(t *testing.T) {
	ctx := context.Background()
	svc := NewService(errStore{}, NewNotifier(), clock.NewFake(epoch))
	raw, _ := envelope(t, alice, bob)
	if _, err := svc.Send(ctx, alice, raw); err == nil {
		t.Fatal("send ignored store error")
	}
	if _, err := svc.Inbox(ctx, bob, time.Second, 1); err == nil {
		t.Fatal("inbox ignored store error")
	}
	db := openDB(t)
	st := NewSQLStore(db)
	_ = db.Close()
	if _, err := st.IsContact(ctx, alice, bob); err == nil {
		t.Fatal("IsContact on closed db")
	}
	if _, err := st.Enqueue(ctx, QueueItem{}); err == nil {
		t.Fatal("Enqueue on closed db")
	}
	if _, err := st.Pending(ctx, bob, 0, 1); err == nil {
		t.Fatal("Pending on closed db")
	}
	if _, err := st.Ack(ctx, bob, []string{alice}); err == nil {
		t.Fatal("Ack on closed db")
	}
	if _, err := NewService(st, NewNotifier(), clock.NewFake(epoch)).Send(ctx, alice, raw); err == nil {
		t.Fatal("send on closed db")
	}
}

func TestHandlers(t *testing.T) {
	f := newFixture(t)
	user := alice
	rt := httpx.NewRouter(httpx.RouterConfig{
		Auth: httpx.AuthFunc(func(context.Context, string) (httpx.Principal, error) {
			return httpx.Principal{UserID: user}, nil
		}),
		Logger: logging.Discard(), Clock: f.clk, Rand: rand.Reader,
	})
	Register(rt, f.svc)
	h := rt.Handler()
	call := func(method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer mst_x")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	raw, mid := envelope(t, alice, bob)
	if rec := call("POST", "/v1/messages", string(raw)); rec.Code != 202 || !strings.Contains(rec.Body.String(), "queued") {
		t.Fatalf("send: %d %s", rec.Code, rec.Body)
	}
	if rec := call("POST", "/v1/messages", string(raw)); rec.Code != 200 || !strings.Contains(rec.Body.String(), "duplicate") {
		t.Fatalf("resend: %d %s", rec.Code, rec.Body)
	}
	if rec := call("POST", "/v1/messages", strings.Repeat("x", proto.MaxEnvelopeBytes+1)); rec.Code != 413 {
		t.Fatalf("oversized: %d", rec.Code)
	}
	toCarol, _ := envelope(t, alice, carol)
	if rec := call("POST", "/v1/messages", string(toCarol)); rec.Code != 403 {
		t.Fatalf("non-contact: %d", rec.Code)
	}
	user = bob
	for _, q := range []string{"wait=-1", "wait=x", "limit=-5"} {
		if rec := call("GET", "/v1/inbox?"+q, ""); rec.Code != 400 {
			t.Errorf("inbox %s: %d", q, rec.Code)
		}
	}
	rec := call("GET", "/v1/inbox?wait=0&limit=500", "")
	var inbox proto.InboxResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &inbox); err != nil || len(inbox.Messages) != 1 {
		t.Fatalf("inbox: %d %s", rec.Code, rec.Body)
	}
	if rec := call("POST", "/v1/inbox/ack", fmt.Sprintf(`{"message_ids":[%q]}`, mid)); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"acked":1`) {
		t.Fatalf("ack: %d %s", rec.Code, rec.Body)
	}
	if rec := call("POST", "/v1/inbox/ack", `{"ids":[]}`); rec.Code != 400 {
		t.Fatalf("bad ack body: %d", rec.Code)
	}
	if rec := call("POST", "/v1/inbox/ack", `{"message_ids":["zz"]}`); rec.Code != 400 {
		t.Fatalf("bad ack id: %d", rec.Code)
	}
	_ = f.db.Close()
	if rec := call("GET", "/v1/inbox?wait=0", ""); rec.Code != 500 {
		t.Fatalf("inbox on closed db: %d", rec.Code)
	}
}
