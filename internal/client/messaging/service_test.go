package messaging

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Abhinav-DROID-NG/MSG/internal/client/localdb"
	"github.com/Abhinav-DROID-NG/MSG/internal/mcrypto"
	"github.com/Abhinav-DROID-NG/MSG/internal/platform/clock"
	"github.com/Abhinav-DROID-NG/MSG/internal/proto"
)

var epoch = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

// fakeRelay is a shared in-memory relay for several fake clients.
type fakeRelay struct {
	queues  map[string][]proto.InboxItem // by recipient id
	names   map[string]string            // id -> username
	acked   map[string][]string
	failInb error
}

type relayClient struct {
	r  *fakeRelay
	id string
}

func (c relayClient) Send(_ context.Context, env *proto.Envelope) (string, error) {
	b, _ := env.Encode()
	c.r.queues[env.To] = append(c.r.queues[env.To], proto.InboxItem{FromUsername: c.r.names[c.id], Envelope: b})
	return proto.ResultQueued, nil
}

func (c relayClient) Inbox(context.Context, time.Duration, int) ([]proto.InboxItem, error) {
	if c.r.failInb != nil {
		return nil, c.r.failInb
	}
	return c.r.queues[c.id], nil
}

func (c relayClient) Ack(_ context.Context, ids []string) (int, error) {
	c.r.acked[c.id] = append(c.r.acked[c.id], ids...)
	var keep []proto.InboxItem
	for _, it := range c.r.queues[c.id] {
		var h struct{ MID string }
		_ = json.Unmarshal(it.Envelope, &h)
		found := false
		for _, id := range ids {
			found = found || id == h.MID
		}
		if !found {
			keep = append(keep, it)
		}
	}
	c.r.queues[c.id] = keep
	return len(ids), nil
}

// fakePeers is a pinned-peer table.
type fakePeers struct {
	peers     map[string]localdb.Peer // by username
	senderErr error
}

func (f *fakePeers) Contact(_ context.Context, name string) (localdb.Peer, error) {
	p, ok := f.peers[name]
	if !ok || !p.IsContact {
		return localdb.Peer{}, errors.New("not in your contacts")
	}
	return p, nil
}

func (f *fakePeers) Sender(_ context.Context, id, _ string) (localdb.Peer, error) {
	if f.senderErr != nil {
		return localdb.Peer{}, f.senderErr
	}
	for _, p := range f.peers {
		if p.UserID == id {
			return p, nil
		}
	}
	return localdb.Peer{}, proto.ErrNotFound
}

func (f *fakePeers) Known(_ context.Context, name string) (localdb.Peer, error) {
	p, ok := f.peers[name]
	if !ok {
		return localdb.Peer{}, proto.ErrNotFound
	}
	return p, nil
}

type client struct {
	svc   *Service
	id    *mcrypto.Identity
	uid   string
	name  string
	peers *fakePeers
	db    *localdb.DB
}

func newClient(t *testing.T, r *fakeRelay, name string) *client {
	t.Helper()
	id, _ := mcrypto.NewIdentity(rand.Reader)
	uid, _ := proto.NewID(rand.Reader)
	db, err := localdb.Open(context.Background(), filepath.Join(t.TempDir(), localdb.FileName), uid, bytes.Repeat([]byte{9}, 32), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	r.names[uid] = name
	c := &client{id: id, uid: uid, name: name, peers: &fakePeers{peers: map[string]localdb.Peer{}}, db: db}
	c.svc = NewService(Config{API: relayClient{r, uid}, Peers: c.peers, Store: db, Self: id, SelfID: uid,
		Clock: clock.NewFake(epoch), Rand: rand.Reader})
	return c
}

// know pins other in c's table (and in the local db, for history's peer id).
func (c *client) know(t *testing.T, other *client, contact bool) {
	p := localdb.Peer{UserID: other.uid, Username: other.name, Bundle: other.id.Bundle(), IsContact: contact}
	c.peers.peers[other.name] = p
	if err := c.db.InsertPeer(context.Background(), p); err != nil && !errors.Is(err, proto.ErrConflict) {
		t.Fatal(err)
	}
}

func newPair(t *testing.T) (*fakeRelay, *client, *client) {
	r := &fakeRelay{queues: map[string][]proto.InboxItem{}, names: map[string]string{}, acked: map[string][]string{}}
	a, b := newClient(t, r, "alice"), newClient(t, r, "bob")
	a.know(t, b, true)
	b.know(t, a, false)
	return r, a, b
}

func TestSendReceiveHistory(t *testing.T) {
	ctx := context.Background()
	_, alice, bob := newPair(t)
	for _, text := range []string{"one", "two", "three"} {
		m, err := alice.svc.Send(ctx, "bob", text)
		if err != nil || !m.Outgoing || m.Peer != "bob" {
			t.Fatalf("Send = %+v %v", m, err)
		}
	}
	msgs, warns, err := bob.svc.Receive(ctx, 0)
	if err != nil || len(warns) != 0 || len(msgs) != 3 || msgs[0].Text != "one" || msgs[2].Peer != "alice" || msgs[0].Outgoing {
		t.Fatalf("Receive = %+v %v %v", msgs, warns, err)
	}
	if again, _, _ := bob.svc.Receive(ctx, 0); len(again) != 0 {
		t.Fatal("acked messages delivered again")
	}
	hist, err := bob.svc.History(ctx, "alice", 2)
	if err != nil || len(hist) != 2 || hist[0].Text != "two" || hist[1].Text != "three" {
		t.Fatalf("History = %+v %v", hist, err)
	}
	hist, _ = alice.svc.History(ctx, "bob", 10)
	if len(hist) != 3 || !hist[0].Outgoing {
		t.Fatalf("sender history = %+v", hist)
	}
	if _, err := alice.svc.History(ctx, "nobody", 10); !errors.Is(err, proto.ErrNotFound) {
		t.Fatalf("history unknown peer: %v", err)
	}
}

func TestSendRefusals(t *testing.T) {
	ctx := context.Background()
	_, alice, bob := newPair(t)
	if _, err := bob.svc.Send(ctx, "alice", "hi"); err == nil {
		t.Fatal("sent to a non-contact")
	}
	if _, err := alice.svc.Send(ctx, "bob", strings.Repeat("x", proto.MaxTextBytes+1)); !errors.Is(err, proto.ErrInvalid) {
		t.Fatalf("oversized text: %v", err)
	}
	if _, err := alice.svc.Send(ctx, "bob", ""); !errors.Is(err, proto.ErrInvalid) {
		t.Fatalf("empty text: %v", err)
	}
	p := alice.peers.peers["bob"]
	p.Bundle.DHPubSig = make([]byte, 64)
	alice.peers.peers["bob"] = p
	if _, err := alice.svc.Send(ctx, "bob", "hi"); !errors.Is(err, mcrypto.ErrBadBundle) {
		t.Fatalf("bad pinned bundle: %v", err)
	}
}

func TestReceiveDropsAndAcksBadEnvelopes(t *testing.T) {
	ctx := context.Background()
	r, alice, bob := newPair(t)
	if _, err := alice.svc.Send(ctx, "bob", "good"); err != nil {
		t.Fatal(err)
	}
	// Tampered copy with a new id (so it is not a duplicate).
	var env proto.Envelope
	_ = json.Unmarshal(r.queues[bob.uid][0].Envelope, &env)
	env.MID = strings.Repeat("e", 32)
	env.CT[0] ^= 1
	tampered, _ := env.Encode()
	// Malformed envelope that still names a message id.
	malformed := []byte(`{"v":9,"mid":"` + strings.Repeat("f", 32) + `"}`)
	r.queues[bob.uid] = append(r.queues[bob.uid],
		proto.InboxItem{FromUsername: "alice", Envelope: tampered},
		proto.InboxItem{FromUsername: "alice", Envelope: malformed},
		proto.InboxItem{FromUsername: "x", Envelope: []byte(`"junk"`)},
	)
	msgs, warns, err := bob.svc.Receive(ctx, 0)
	if err != nil || len(msgs) != 1 || len(warns) != 3 {
		t.Fatalf("Receive = %d msgs, warnings %q, %v", len(msgs), warns, err)
	}
	acked := r.acked[bob.uid]
	if len(acked) != 3 || !contains(acked, env.MID) || !contains(acked, strings.Repeat("f", 32)) {
		t.Fatalf("acked = %v", acked)
	}
	// The id-less item cannot be acked; it stays queued until it expires.
	if len(r.queues[bob.uid]) != 1 {
		t.Fatalf("queue = %d items", len(r.queues[bob.uid]))
	}
	r.queues[bob.uid] = nil
	// A message from an unknown sender is dropped, acked and reported.
	carol := newClient(t, r, "carol")
	carol.know(t, bob, true)
	if _, err := carol.svc.Send(ctx, "bob", "who am i"); err != nil {
		t.Fatal(err)
	}
	if msgs, warns, _ := bob.svc.Receive(ctx, 0); len(msgs) != 0 || len(warns) != 1 || !strings.Contains(warns[0], "carol") {
		t.Fatalf("unknown sender: %v %v", msgs, warns)
	}
	// Unknown payload kinds are stored and shown as unsupported.
	bob.know(t, carol, false)
	keys, _ := mcrypto.VerifyBundle(bob.id.Bundle())
	sealed, _ := mcrypto.Seal(rand.Reader, carol.id, carol.uid, mcrypto.Peer{ID: bob.uid, Keys: keys}, strings.Repeat("9", 32), 1, []byte(`{"k":"sticker","id":7}`))
	_, _ = relayClient{r, carol.uid}.Send(ctx, sealed)
	msgs, _, _ = bob.svc.Receive(ctx, 0)
	if len(msgs) != 1 || msgs[0].Text != proto.UnsupportedText {
		t.Fatalf("unknown kind: %+v", msgs)
	}
	if hist, _ := bob.svc.History(ctx, "carol", 5); len(hist) != 1 || hist[0].Text != proto.UnsupportedText {
		t.Fatalf("unknown kind in history: %+v", hist)
	}
}

func TestReceiveIdempotentAndTransientErrors(t *testing.T) {
	ctx := context.Background()
	r, alice, bob := newPair(t)
	if _, err := alice.svc.Send(ctx, "bob", "once"); err != nil {
		t.Fatal(err)
	}
	dup := r.queues[bob.uid][0]
	r.queues[bob.uid] = append(r.queues[bob.uid], dup) // delivered twice
	msgs, _, err := bob.svc.Receive(ctx, 0)
	if err != nil || len(msgs) != 1 {
		t.Fatalf("duplicate delivery stored twice: %d %v", len(msgs), err)
	}
	if hist, _ := bob.svc.History(ctx, "alice", 10); len(hist) != 1 {
		t.Fatalf("history has %d entries", len(hist))
	}
	// Transient sender lookup failure: nothing is acked, error returned.
	if _, err := alice.svc.Send(ctx, "bob", "later"); err != nil {
		t.Fatal(err)
	}
	before := len(r.acked[bob.uid])
	bob.peers.senderErr = proto.ErrUnreachable
	if _, _, err := bob.svc.Receive(ctx, 0); !errors.Is(err, proto.ErrUnreachable) {
		t.Fatalf("transient: %v", err)
	}
	if len(r.acked[bob.uid]) != before || len(r.queues[bob.uid]) != 1 {
		t.Fatal("message acked despite transient failure")
	}
	bob.peers.senderErr = nil
	if msgs, _, _ := bob.svc.Receive(ctx, 0); len(msgs) != 1 || msgs[0].Text != "later" {
		t.Fatalf("retry = %+v", msgs)
	}
	r.failInb = proto.ErrUnreachable
	if _, _, err := bob.svc.Receive(ctx, 0); !errors.Is(err, proto.ErrUnreachable) {
		t.Fatalf("inbox offline: %v", err)
	}
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}
