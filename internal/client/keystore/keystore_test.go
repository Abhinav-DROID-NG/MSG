package keystore

import (
	"bytes"
	"crypto/rand"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Abhinav-DROID-NG/MSG/internal/mcrypto"
	"github.com/Abhinav-DROID-NG/MSG/internal/platform/clock"
)

var epoch = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

func mode(t *testing.T, path string) os.FileMode {
	t.Helper()
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return st.Mode().Perm()
}

func TestStoreRoundTrip(t *testing.T) {
	home := t.TempDir()
	s := NewStore(home)
	if s.Exists() {
		t.Fatal("empty home has a keystore")
	}
	if _, err := s.Load(); !errors.Is(err, ErrNoKeystore) {
		t.Fatalf("Load = %v", err)
	}
	if _, _, err := s.Unlock(make([]byte, 32)); !errors.Is(err, ErrNoKeystore) {
		t.Fatalf("Unlock = %v", err)
	}
	params, _ := mcrypto.NewKDFParams(rand.Reader, 1000)
	key, _ := mcrypto.DeriveKeystoreKey("correct horse", params)
	ks := &mcrypto.Keystore{V: mcrypto.KeystoreVersion, KDF: params, Profile: mcrypto.Profile{Username: "alice"}}
	if err := s.Reseal(rand.Reader, key, ks, mcrypto.Secrets{Token: "mst_1"}); err != nil {
		t.Fatal(err)
	}
	if !s.Exists() || mode(t, s.Path()) != 0o600 {
		t.Fatalf("keystore mode = %o", mode(t, s.Path()))
	}
	got, sec, err := s.Unlock(key)
	if err != nil || sec.Token != "mst_1" || got.Profile.Username != "alice" {
		t.Fatalf("Unlock = %+v %v", got, err)
	}
	wrong, _ := mcrypto.DeriveKeystoreKey("wrong horse", params)
	if _, _, err := s.Unlock(wrong); !errors.Is(err, mcrypto.ErrWrongPassword) {
		t.Fatalf("wrong key: %v", err)
	}
	if err := s.Reseal(rand.Reader, []byte("short"), ks, sec); err == nil {
		t.Fatal("Reseal with bad key succeeded")
	}
	entries, _ := os.ReadDir(home)
	if len(entries) != 1 {
		t.Fatalf("temporary files left behind: %v", entries)
	}
	if err := os.WriteFile(s.Path(), []byte("garbage"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Load(); err == nil {
		t.Fatal("garbage keystore parsed")
	}
	if os.Getuid() != 0 {
		if err := os.Chmod(home, 0o500); err != nil {
			t.Fatal(err)
		}
		err := s.Save(ks)
		_ = os.Chmod(home, 0o700)
		if err == nil {
			t.Fatal("Save into read-only dir succeeded")
		}
	}
	if err := s.Remove(); err != nil || s.Exists() {
		t.Fatalf("Remove = %v", err)
	}
	if err := s.Remove(); err != nil {
		t.Fatalf("Remove missing = %v", err)
	}
	if err := os.Mkdir(s.Path(), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Load(); err == nil || errors.Is(err, ErrNoKeystore) {
		t.Fatalf("Load of a directory = %v", err)
	}
	_ = os.WriteFile(filepath.Join(s.Path(), "f"), nil, 0o600)
	if err := s.Remove(); err == nil {
		t.Fatal("Remove of a non-empty directory succeeded")
	}
}

func TestCache(t *testing.T) {
	rt := filepath.Join(t.TempDir(), "run", "msg")
	clk := clock.NewFake(epoch)
	c := NewCache(rt, "/home/alice/.local/share/msg", clk)
	other := NewCache(rt, "/home/bob/.local/share/msg", clk)
	if c.Path() == other.Path() {
		t.Fatal("different homes share a cache file")
	}
	if _, err := c.Get(); !errors.Is(err, ErrLocked) {
		t.Fatalf("empty Get = %v", err)
	}
	key := bytes.Repeat([]byte{7}, 32)
	if err := c.Put(key); err != nil {
		t.Fatal(err)
	}
	if mode(t, rt) != 0o700 || mode(t, c.Path()) != 0o600 {
		t.Fatalf("modes dir=%o file=%o", mode(t, rt), mode(t, c.Path()))
	}
	if got, err := c.Get(); err != nil || !bytes.Equal(got, key) {
		t.Fatalf("Get = %x %v", got, err)
	}
	clk.Advance(CacheTTL)
	if _, err := c.Get(); !errors.Is(err, ErrLocked) {
		t.Fatalf("expired Get = %v", err)
	}
	if _, err := os.Stat(c.Path()); !os.IsNotExist(err) {
		t.Fatal("expired cache not deleted")
	}
	if err := os.WriteFile(c.Path(), []byte("junk"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Get(); !errors.Is(err, ErrLocked) {
		t.Fatalf("junk Get = %v", err)
	}
	if err := c.Delete(); err != nil {
		t.Fatalf("Delete missing = %v", err)
	}
	// A pre-existing, too-open directory is tightened.
	if err := os.Chmod(rt, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := c.Put(key); err != nil || mode(t, rt) != 0o700 {
		t.Fatalf("Put did not tighten dir: %v %o", err, mode(t, rt))
	}
	// A file where the directory should be is refused.
	file := filepath.Join(t.TempDir(), "notadir")
	_ = os.WriteFile(file, nil, 0o600)
	if err := NewCache(file, "/h", clk).Put(key); err == nil {
		t.Fatal("Put into a file path succeeded")
	}
}

func TestCacheReadErrors(t *testing.T) {
	rt := t.TempDir()
	c := NewCache(rt, "relative/home", clock.NewFake(epoch))
	if err := os.Mkdir(c.Path(), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Get(); err == nil || errors.Is(err, ErrLocked) {
		t.Fatalf("Get on a directory = %v", err)
	}
	if err := os.WriteFile(filepath.Join(c.Path(), "f"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := c.Delete(); err == nil {
		t.Fatal("Delete of a non-empty directory succeeded")
	}
}

func TestRuntimeDir(t *testing.T) {
	if d := RuntimeDir(func(string) string { return "/run/user/1000" }); d != "/run/user/1000/msg" {
		t.Errorf("RuntimeDir = %s", d)
	}
	if d := RuntimeDir(func(string) string { return "" }); !strings.HasPrefix(filepath.Base(d), "msg-") {
		t.Errorf("fallback RuntimeDir = %s", d)
	}
}
