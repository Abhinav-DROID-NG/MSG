package localdb

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"path/filepath"
	"testing"

	"github.com/Abhinav-DROID-NG/MSG/internal/mcrypto"
	"github.com/Abhinav-DROID-NG/MSG/internal/proto"
)

func openTest(t *testing.T, path, user string, key []byte) *DB {
	t.Helper()
	db, err := Open(context.Background(), path, user, key, rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return db
}

func TestPeers(t *testing.T) {
	ctx := context.Background()
	key := bytes.Repeat([]byte{1}, 32)
	db := openTest(t, filepath.Join(t.TempDir(), FileName), "me", key)
	defer db.Close()
	bob := Peer{UserID: "b", Username: "bob", Bundle: proto.Bundle{SignPub: []byte{1}, DHPub: []byte{2}, DHPubSig: []byte{3}}, FirstSeen: 5}
	if err := db.InsertPeer(ctx, bob); err != nil {
		t.Fatal(err)
	}
	if err := db.InsertPeer(ctx, bob); !errors.Is(err, proto.ErrConflict) {
		t.Fatalf("duplicate pin: %v", err)
	}
	if p, err := db.PeerByUsername(ctx, "BOB"); err != nil || p.UserID != "b" || p.IsContact {
		t.Fatalf("PeerByUsername = %+v %v", p, err)
	}
	if _, err := db.PeerByID(ctx, "nobody"); !errors.Is(err, proto.ErrNotFound) {
		t.Fatalf("missing peer: %v", err)
	}
	if list, _ := db.Contacts(ctx); len(list) != 0 {
		t.Fatal("non-contact listed")
	}
	if err := db.SetContact(ctx, "b"); err != nil {
		t.Fatal(err)
	}
	if err := db.SetContact(ctx, "nobody"); !errors.Is(err, proto.ErrNotFound) {
		t.Fatalf("SetContact missing: %v", err)
	}
	list, err := db.Contacts(ctx)
	if err != nil || len(list) != 1 || !list[0].IsContact || !bytes.Equal(list[0].Bundle.DHPub, []byte{2}) {
		t.Fatalf("Contacts = %+v %v", list, err)
	}
}

func TestMessagesSealedAndOrdered(t *testing.T) {
	ctx := context.Background()
	key := bytes.Repeat([]byte{1}, 32)
	path := filepath.Join(t.TempDir(), FileName)
	db := openTest(t, path, "me", key)
	_ = db.InsertPeer(ctx, Peer{UserID: "b", Username: "bob", Bundle: proto.Bundle{SignPub: []byte{1}, DHPub: []byte{1}, DHPubSig: []byte{1}}})
	for i := 0; i < 5; i++ {
		dir := DirIn
		if i%2 == 1 {
			dir = DirOut
		}
		ok, err := db.InsertMessage(ctx, Message{ID: fmt.Sprintf("m%d", i), PeerID: "b", Direction: dir, Payload: []byte(fmt.Sprintf(`{"k":"text","t":"secret %d"}`, i)), SentAt: int64(i)})
		if err != nil || !ok {
			t.Fatalf("insert %d: %v", i, err)
		}
	}
	if ok, err := db.InsertMessage(ctx, Message{ID: "m0", PeerID: "b", Direction: DirIn, Payload: []byte("x")}); err != nil || ok {
		t.Fatalf("duplicate insert = %v %v", ok, err)
	}
	if _, err := db.InsertMessage(ctx, Message{ID: "m9", PeerID: "b", Direction: "sideways", Payload: []byte("x")}); err == nil {
		t.Fatal("bad direction accepted")
	}
	hist, err := db.History(ctx, "b", 3)
	if err != nil || len(hist) != 3 || hist[0].ID != "m2" || hist[2].ID != "m4" || string(hist[2].Payload) != `{"k":"text","t":"secret 4"}` {
		t.Fatalf("History = %+v %v", hist, err)
	}
	// Contents are sealed on disk.
	var raw []byte
	if err := db.pair.R.QueryRow(`SELECT content FROM messages WHERE id='m1'`).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(raw, []byte("secret")) {
		t.Fatal("plaintext stored")
	}
	// Ciphertext moved to another row does not open.
	if _, err := db.pair.W.Exec(`UPDATE messages SET content = (SELECT content FROM messages WHERE id='m0') WHERE id='m1'`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.History(ctx, "b", 10); !errors.Is(err, mcrypto.ErrDecrypt) {
		t.Fatalf("moved ciphertext: %v", err)
	}
	_ = db.Close()
	if _, err := Open(ctx, path, "someone-else", key, rand.Reader); !errors.Is(err, ErrWrongAccount) {
		t.Fatalf("other account: %v", err)
	}
	db2 := openTest(t, path, "me", key)
	defer db2.Close()
	if hist, _ := db2.History(ctx, "nobody", 10); len(hist) != 0 {
		t.Fatal("history for unknown peer")
	}
}

func TestOpenAndClosedErrors(t *testing.T) {
	ctx := context.Background()
	key := bytes.Repeat([]byte{1}, 32)
	if _, err := Open(ctx, filepath.Join(t.TempDir(), FileName), "me", []byte("short"), rand.Reader); err == nil {
		t.Fatal("short key accepted")
	}
	if _, err := Open(ctx, t.TempDir(), "me", key, rand.Reader); err == nil {
		t.Fatal("directory accepted as database")
	}
	db := openTest(t, filepath.Join(t.TempDir(), FileName), "me", key)
	_ = db.Close()
	if _, err := db.Contacts(ctx); err == nil {
		t.Fatal("Contacts on closed db")
	}
	if _, err := db.History(ctx, "b", 1); err == nil {
		t.Fatal("History on closed db")
	}
	if err := db.SetContact(ctx, "b"); err == nil {
		t.Fatal("SetContact on closed db")
	}
	if _, err := db.InsertMessage(ctx, Message{ID: "x", Payload: []byte("p")}); err == nil {
		t.Fatal("InsertMessage on closed db / wiped key")
	}
	if err := db.bindAccount(ctx, "me"); err == nil {
		t.Fatal("bindAccount on closed db")
	}
}
