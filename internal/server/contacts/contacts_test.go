package contacts

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/Abhinav-DROID-NG/MSG/internal/platform/clock"
	"github.com/Abhinav-DROID-NG/MSG/internal/platform/logging"
	"github.com/Abhinav-DROID-NG/MSG/internal/platform/sqlite"
	"github.com/Abhinav-DROID-NG/MSG/internal/proto"
	"github.com/Abhinav-DROID-NG/MSG/internal/server/httpx"
	"github.com/Abhinav-DROID-NG/MSG/internal/server/migrations"
)

var epoch = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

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
	for _, u := range []struct{ id, name string }{{"u1", "alice"}, {"u2", "bob"}, {"u3", "carol"}} {
		_, err := p.W.Exec(`INSERT INTO users VALUES (?, ?, 'h', x'01', x'02', x'03', 1)`, u.id, u.name)
		if err != nil {
			t.Fatal(err)
		}
	}
	return p
}

func TestServiceAndStore(t *testing.T) {
	ctx := context.Background()
	svc := NewService(NewSQLStore(openDB(t)), clock.NewFake(epoch))
	u, err := svc.Find(ctx, "BOB")
	if err != nil || u.ID != "u2" || string(u.Bundle.SignPub) != "\x01" {
		t.Fatalf("Find = %+v, %v", u, err)
	}
	if _, err := svc.Find(ctx, "nobody"); !errors.Is(err, proto.ErrNotFound) {
		t.Fatalf("Find unknown: %v", err)
	}
	if _, err := svc.Find(ctx, "!!"); !errors.Is(err, proto.ErrInvalid) {
		t.Fatalf("Find invalid: %v", err)
	}
	if list, err := svc.List(ctx, "u1"); err != nil || len(list) != 0 || list == nil {
		t.Fatalf("empty list = %v, %v", list, err)
	}
	for _, name := range []string{"carol", "bob", "bob"} {
		if _, err := svc.Add(ctx, "u1", name); err != nil {
			t.Fatalf("Add %s: %v", name, err)
		}
	}
	if _, err := svc.Add(ctx, "u1", "alice"); !errors.Is(err, proto.ErrInvalid) {
		t.Fatalf("Add self: %v", err)
	}
	if _, err := svc.Add(ctx, "u1", "nobody"); !errors.Is(err, proto.ErrNotFound) {
		t.Fatalf("Add unknown: %v", err)
	}
	list, err := svc.List(ctx, "u1")
	if err != nil || len(list) != 2 || list[0].Username != "bob" || list[1].Username != "carol" {
		t.Fatalf("List = %+v, %v", list, err)
	}
	if list, _ := svc.List(ctx, "u2"); len(list) != 0 {
		t.Fatal("contacts are not one-directional")
	}
}

func TestStoreErrors(t *testing.T) {
	ctx := context.Background()
	db := openDB(t)
	s := NewSQLStore(db)
	if err := s.Add(ctx, "u1", "missing", 1); !sqlite.IsConstraint(err) {
		t.Fatalf("dangling contact: %v", err)
	}
	_ = db.Close()
	if _, err := s.List(ctx, "u1"); err == nil {
		t.Fatal("List on closed db succeeded")
	}
	if _, err := s.UserByUsername(ctx, "bob"); err == nil {
		t.Fatal("UserByUsername on closed db succeeded")
	}
}

func TestHandlers(t *testing.T) {
	clk := clock.NewFake(epoch)
	rt := httpx.NewRouter(httpx.RouterConfig{
		Auth: httpx.AuthFunc(func(context.Context, string) (httpx.Principal, error) {
			return httpx.Principal{UserID: "u1", SessionID: "s1"}, nil
		}),
		Logger: logging.Discard(), Clock: clk, Rand: rand.Reader,
	})
	Register(rt, NewService(NewSQLStore(openDB(t)), clk))
	h := rt.Handler()
	call := func(method, path string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, nil)
		req.Header.Set("Authorization", "Bearer mst_x")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	if rec := call("GET", "/v1/users/bob"); rec.Code != 200 {
		t.Fatalf("find: %d", rec.Code)
	}
	if rec := call("GET", "/v1/users/zed"); rec.Code != 404 {
		t.Fatalf("find unknown: %d", rec.Code)
	}
	if rec := call("PUT", "/v1/contacts/bob"); rec.Code != 200 {
		t.Fatalf("add: %d", rec.Code)
	}
	if rec := call("PUT", "/v1/contacts/alice"); rec.Code != 400 {
		t.Fatalf("add self: %d", rec.Code)
	}
	rec := call("GET", "/v1/contacts")
	var resp proto.ContactsResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil || len(resp.Contacts) != 1 || resp.Contacts[0].Username != "bob" {
		t.Fatalf("list: %d %s", rec.Code, rec.Body)
	}
}

func TestListHandlerError(t *testing.T) {
	clk := clock.NewFake(epoch)
	rt := httpx.NewRouter(httpx.RouterConfig{
		Auth: httpx.AuthFunc(func(context.Context, string) (httpx.Principal, error) {
			return httpx.Principal{UserID: "u1"}, nil
		}),
		Logger: logging.Discard(), Clock: clk, Rand: rand.Reader,
	})
	db := openDB(t)
	Register(rt, NewService(NewSQLStore(db), clk))
	_ = db.Close()
	req := httptest.NewRequest("GET", "/v1/contacts", nil)
	req.Header.Set("Authorization", "Bearer mst_x")
	rec := httptest.NewRecorder()
	rt.Handler().ServeHTTP(rec, req)
	if rec.Code != 500 {
		t.Fatalf("list on closed db: %d", rec.Code)
	}
}
