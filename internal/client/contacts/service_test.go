package contacts

import (
	"bytes"
	"context"
	"crypto/rand"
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

const selfID = "00000000000000000000000000000000"

type fakeAPI struct {
	users    map[string]proto.PublicUser
	contacts []string
	err      error
}

func (f *fakeAPI) User(_ context.Context, name string) (proto.PublicUser, error) {
	if f.err != nil {
		return proto.PublicUser{}, f.err
	}
	u, ok := f.users[name]
	if !ok {
		return proto.PublicUser{}, proto.ErrNotFound
	}
	return u, nil
}

func (f *fakeAPI) AddContact(ctx context.Context, name string) (proto.PublicUser, error) {
	u, err := f.User(ctx, name)
	if err == nil {
		f.contacts = append(f.contacts, name)
	}
	return u, err
}

func (f *fakeAPI) Contacts(ctx context.Context) ([]proto.PublicUser, error) {
	if f.err != nil {
		return nil, f.err
	}
	var out []proto.PublicUser
	for _, n := range f.contacts {
		out = append(out, f.users[n])
	}
	return out, nil
}

func publicUser(t *testing.T, id, name string) proto.PublicUser {
	t.Helper()
	ident, err := mcrypto.NewIdentity(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return proto.PublicUser{ID: id, Username: name, Bundle: ident.Bundle()}
}

func newFixture(t *testing.T) (*Service, *fakeAPI, *localdb.DB) {
	t.Helper()
	db, err := localdb.Open(context.Background(), filepath.Join(t.TempDir(), localdb.FileName), selfID, bytes.Repeat([]byte{1}, 32), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	api := &fakeAPI{users: map[string]proto.PublicUser{
		"alice": publicUser(t, selfID, "alice"),
		"bob":   publicUser(t, strings.Repeat("b", 32), "bob"),
		"carol": publicUser(t, strings.Repeat("c", 32), "carol"),
	}}
	return NewService(api, db, clock.NewFake(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)), selfID), api, db
}

func TestFindAddListContact(t *testing.T) {
	ctx := context.Background()
	svc, api, _ := newFixture(t)
	p, err := svc.Find(ctx, "Bob")
	if err != nil || p.UserID != api.users["bob"].ID || p.IsContact {
		t.Fatalf("Find = %+v %v", p, err)
	}
	if _, err := svc.Contact(ctx, "bob"); !errors.Is(err, ErrNotContact) {
		t.Fatalf("Contact before add: %v", err)
	}
	if _, err := svc.Contact(ctx, "nobody"); !errors.Is(err, ErrNotContact) {
		t.Fatalf("Contact unknown: %v", err)
	}
	if p, err := svc.Add(ctx, "bob"); err != nil || !p.IsContact {
		t.Fatalf("Add = %+v %v", p, err)
	}
	if p, err := svc.Contact(ctx, "BOB"); err != nil || p.Username != "bob" {
		t.Fatalf("Contact after add = %+v %v", p, err)
	}
	if _, err := svc.Add(ctx, "alice"); !errors.Is(err, proto.ErrInvalid) {
		t.Fatalf("add self: %v", err)
	}
	if _, err := svc.Find(ctx, "nobody"); !errors.Is(err, proto.ErrNotFound) {
		t.Fatalf("find unknown: %v", err)
	}
	if _, err := svc.Find(ctx, "!"); !errors.Is(err, proto.ErrInvalid) {
		t.Fatalf("find invalid: %v", err)
	}
	// A contact known to the server but not yet local (for example after a
	// lost local database) is pinned and marked by List.
	api.contacts = append(api.contacts, "carol")
	list, err := svc.List(ctx)
	if err != nil || len(list) != 2 || !list[1].IsContact {
		t.Fatalf("List = %+v %v", list, err)
	}
	if _, err := svc.Contact(ctx, "carol"); err != nil {
		t.Fatalf("carol not a local contact: %v", err)
	}
	if p, err := svc.Known(ctx, "carol"); err != nil || p.UserID != api.users["carol"].ID {
		t.Fatalf("Known = %+v %v", p, err)
	}
	api.err = proto.ErrUnreachable
	if _, err := svc.List(ctx); !errors.Is(err, proto.ErrUnreachable) {
		t.Fatalf("List offline: %v", err)
	}
	if _, err := svc.Add(ctx, "bob"); !errors.Is(err, proto.ErrUnreachable) {
		t.Fatalf("Add offline: %v", err)
	}
}

func TestKeyPinningMismatch(t *testing.T) {
	ctx := context.Background()
	svc, api, _ := newFixture(t)
	if _, err := svc.Add(ctx, "bob"); err != nil {
		t.Fatal(err)
	}
	pinned := mcrypto.Fingerprint(api.users["bob"].Bundle)
	// The server now lies about bob's keys.
	evil := publicUser(t, api.users["bob"].ID, "bob")
	api.users["bob"] = evil
	_, err := svc.Find(ctx, "bob")
	var mm *MismatchError
	if !errors.As(err, &mm) || !errors.Is(err, ErrKeyMismatch) {
		t.Fatalf("mismatch not detected: %v", err)
	}
	if mm.Pinned != pinned || mm.Received != mcrypto.Fingerprint(evil.Bundle) ||
		!strings.Contains(err.Error(), pinned) || !strings.Contains(err.Error(), mm.Received) {
		t.Fatalf("error does not name both fingerprints: %v", err)
	}
	if _, err := svc.List(ctx); !errors.Is(err, ErrKeyMismatch) {
		t.Fatalf("List accepted swapped keys: %v", err)
	}
	// Same username, different user id.
	api.users["bob"] = publicUser(t, strings.Repeat("d", 32), "bob")
	if _, err := svc.Find(ctx, "bob"); !errors.Is(err, ErrKeyMismatch) {
		t.Fatalf("new id for pinned username: %v", err)
	}
	// Invalid bundle and invalid id.
	bad := api.users["carol"]
	bad.Bundle.DHPubSig = make([]byte, 64)
	api.users["carol"] = bad
	if _, err := svc.Find(ctx, "carol"); !errors.Is(err, ErrKeyMismatch) {
		t.Fatalf("bad bundle accepted: %v", err)
	}
	api.users["dave"] = publicUser(t, "not-an-id", "dave")
	if _, err := svc.Find(ctx, "dave"); !errors.Is(err, proto.ErrInternal) {
		t.Fatalf("bad id accepted: %v", err)
	}
}

func TestSender(t *testing.T) {
	ctx := context.Background()
	svc, api, _ := newFixture(t)
	carol := api.users["carol"]
	p, err := svc.Sender(ctx, carol.ID, "carol")
	if err != nil || p.UserID != carol.ID || p.IsContact {
		t.Fatalf("Sender unknown = %+v %v", p, err)
	}
	// Known now: no server call needed.
	api.err = proto.ErrUnreachable
	if _, err := svc.Sender(ctx, carol.ID, "whatever"); err != nil {
		t.Fatalf("Sender pinned: %v", err)
	}
	if _, err := svc.Sender(ctx, api.users["bob"].ID, "bob"); !errors.Is(err, proto.ErrUnreachable) {
		t.Fatalf("Sender offline: %v", err)
	}
	api.err = nil
	if _, err := svc.Sender(ctx, strings.Repeat("e", 32), "bob"); !errors.Is(err, ErrKeyMismatch) {
		t.Fatalf("Sender id mismatch: %v", err)
	}
	if _, err := svc.Sender(ctx, strings.Repeat("e", 32), "!!"); !errors.Is(err, proto.ErrInvalid) {
		t.Fatalf("Sender bad username: %v", err)
	}
}

func TestStoreErrors(t *testing.T) {
	ctx := context.Background()
	svc, _, db := newFixture(t)
	_ = db.Close()
	if _, err := svc.Find(ctx, "bob"); err == nil {
		t.Fatal("Find with closed db")
	}
	if _, err := svc.Sender(ctx, strings.Repeat("b", 32), "bob"); err == nil {
		t.Fatal("Sender with closed db")
	}
	if _, err := svc.Contact(ctx, "bob"); err == nil {
		t.Fatal("Contact with closed db")
	}
}
