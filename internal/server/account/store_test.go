package account

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/Abhinav-DROID-NG/MSG/internal/platform/sqlite"
	"github.com/Abhinav-DROID-NG/MSG/internal/proto"
	"github.com/Abhinav-DROID-NG/MSG/internal/server/migrations"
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
	return p
}

func testUser(id, name string) User {
	return User{ID: id, Username: name, PasswordHash: "h", Bundle: proto.Bundle{SignPub: []byte{1}, DHPub: []byte{2}, DHPubSig: []byte{3}}, CreatedAt: 1}
}

func testSession(id, userID string) Session {
	return Session{ID: id, TokenHash: "th-" + id, UserID: userID, CreatedAt: 1, ExpiresAt: 100, LastSeenAt: 1}
}

func TestSQLStore(t *testing.T) {
	ctx := context.Background()
	s := NewSQLStore(openDB(t))
	if err := s.CreateUser(ctx, testUser("u1", "alice"), testSession("s1", "u1")); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateUser(ctx, testUser("u2", "ALICE"), testSession("s2", "u2")); !errors.Is(err, proto.ErrConflict) {
		t.Fatalf("duplicate username: %v", err)
	}
	if _, err := s.SessionByTokenHash(ctx, "th-s2"); !errors.Is(err, proto.ErrNotFound) {
		t.Fatal("failed registration left a session behind")
	}
	u, err := s.UserByUsername(ctx, "Alice")
	if err != nil || u.ID != "u1" || string(u.Bundle.DHPub) != "\x02" {
		t.Fatalf("UserByUsername = %+v, %v", u, err)
	}
	if _, err := s.UserByUsername(ctx, "bob"); !errors.Is(err, proto.ErrNotFound) {
		t.Fatalf("missing user: %v", err)
	}
	if err := s.SetPasswordHash(ctx, "u1", "h2"); err != nil {
		t.Fatal(err)
	}
	if u, _ := s.UserByUsername(ctx, "alice"); u.PasswordHash != "h2" {
		t.Fatal("password hash not updated")
	}
	if err := s.CreateSession(ctx, testSession("s3", "u1")); err != nil {
		t.Fatal(err)
	}
	if err := s.TouchSession(ctx, "s3", 50); err != nil {
		t.Fatal(err)
	}
	sess, err := s.SessionByTokenHash(ctx, "th-s3")
	if err != nil || sess.LastSeenAt != 50 || sess.UserID != "u1" {
		t.Fatalf("session = %+v, %v", sess, err)
	}
	if err := s.DeleteSession(ctx, "s3"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SessionByTokenHash(ctx, "th-s3"); !errors.Is(err, proto.ErrNotFound) {
		t.Fatal("session not deleted")
	}
	if err := s.CreateSession(ctx, testSession("s4", "nobody")); err == nil {
		t.Fatal("session for unknown user accepted")
	}
}
