package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"
)

func openTest(t *testing.T) *Pair {
	t.Helper()
	p, err := Open(context.Background(), Options{Path: filepath.Join(t.TempDir(), "test.db")})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = p.Close() })
	return p
}

func exec(t *testing.T, db *sql.DB, q string, args ...any) {
	t.Helper()
	if _, err := db.ExecContext(context.Background(), q, args...); err != nil {
		t.Fatalf("exec %q: %v", q, err)
	}
}

func TestOpenValidation(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	cases := []struct {
		name string
		opts Options
	}{
		{"empty path", Options{}},
		{"question mark", Options{Path: filepath.Join(dir, "a?b.db")}},
		{"bad sync", Options{Path: filepath.Join(dir, "x.db"), Synchronous: "WRONG"}},
		{"missing dir", Options{Path: filepath.Join(dir, "nope", "x.db")}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := Open(ctx, tc.opts); err == nil {
				t.Fatal("expected error")
			}
		})
	}
}

func TestPragmasReadBack(t *testing.T) {
	for _, sync := range []string{"", "normal", SyncExtra} {
		t.Run("sync="+sync, func(t *testing.T) {
			p, err := Open(context.Background(), Options{Path: filepath.Join(t.TempDir(), "p.db"), Synchronous: sync, Readers: 2})
			if err != nil {
				t.Fatal(err)
			}
			defer p.Close()
			var mode string
			if err := p.W.QueryRow("PRAGMA journal_mode").Scan(&mode); err != nil || mode != "wal" {
				t.Fatalf("journal_mode = %q, %v", mode, err)
			}
			var qo int
			if err := p.R.QueryRow("PRAGMA query_only").Scan(&qo); err != nil || qo != 1 {
				t.Fatalf("reader query_only = %d, %v", qo, err)
			}
			if _, err := p.R.Exec("CREATE TABLE nope(x)"); err == nil {
				t.Fatal("reader pool accepted a write")
			}
		})
	}
}

func TestVersionAtLeast(t *testing.T) {
	cases := map[string]bool{"3.35.0": true, "3.45.1": true, "4.0": true, "3.34.9": false, "2.99": false, "x.y": false, "3": false}
	for v, want := range cases {
		if got := versionAtLeast(v, 3, 35); got != want {
			t.Errorf("versionAtLeast(%q) = %v, want %v", v, got, want)
		}
	}
}

func TestTypeRoundTrip(t *testing.T) {
	p := openTest(t)
	exec(t, p.W, "CREATE TABLE t(i INTEGER, r REAL, s TEXT, b BLOB, n TEXT)")
	blob := []byte{0, 1, 2, 255}
	exec(t, p.W, "INSERT INTO t VALUES(?,?,?,?,?)", int64(1)<<62, 3.5, "héllo", blob, nil)
	var (
		i int64
		r float64
		s string
		b []byte
		n sql.NullString
	)
	if err := p.R.QueryRow("SELECT i,r,s,b,n FROM t").Scan(&i, &r, &s, &b, &n); err != nil {
		t.Fatal(err)
	}
	if i != 1<<62 || r != 3.5 || s != "héllo" || string(b) != string(blob) || n.Valid {
		t.Fatalf("round trip mismatch: %v %v %q %v %v", i, r, s, b, n)
	}
}

func TestNullVersusEmpty(t *testing.T) {
	p := openTest(t)
	exec(t, p.W, "CREATE TABLE t(id INTEGER PRIMARY KEY, v TEXT, b BLOB)")
	exec(t, p.W, "INSERT INTO t(id,v,b) VALUES(1,'',x''),(2,NULL,NULL)")
	for id, wantValid := range map[int]bool{1: true, 2: false} {
		var v sql.NullString
		var isNull bool
		if err := p.R.QueryRow("SELECT v, b IS NULL FROM t WHERE id=?", id).Scan(&v, &isNull); err != nil {
			t.Fatal(err)
		}
		if v.Valid != wantValid || isNull == wantValid {
			t.Fatalf("id %d: valid=%v blobNull=%v", id, v.Valid, isNull)
		}
	}
}

func TestReturningAndNamedArgs(t *testing.T) {
	p := openTest(t)
	exec(t, p.W, "CREATE TABLE t(id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT)")
	var id int64
	err := p.W.QueryRow("INSERT INTO t(name) VALUES(:name) RETURNING id", sql.Named("name", "a")).Scan(&id)
	if err != nil || id != 1 {
		t.Fatalf("returning id=%d err=%v", id, err)
	}
	var name string
	if err := p.R.QueryRow("SELECT name FROM t WHERE id=$id", sql.Named("id", id)).Scan(&name); err != nil || name != "a" {
		t.Fatalf("named select %q %v", name, err)
	}
}

func TestErrorClassification(t *testing.T) {
	p := openTest(t)
	exec(t, p.W, "CREATE TABLE u(id INTEGER PRIMARY KEY, name TEXT UNIQUE, age INTEGER CHECK(age > 0))")
	exec(t, p.W, "INSERT INTO u VALUES(1,'a',1)")
	_, err := p.W.Exec("INSERT INTO u VALUES(2,'a',1)")
	if !IsUnique(err) || !IsConstraint(err) || IsBusy(err) {
		t.Fatalf("unique violation not classified: %v", err)
	}
	_, err = p.W.Exec("INSERT INTO u VALUES(1,'b',1)")
	if !IsUnique(err) {
		t.Fatalf("primary key violation not classified as unique: %v", err)
	}
	_, err = p.W.Exec("INSERT INTO u VALUES(3,'c',0)")
	if IsUnique(err) || !IsConstraint(err) {
		t.Fatalf("check violation misclassified: %v", err)
	}
	conv := Convert(err)
	var se *Error
	if !errors.As(conv, &se) || se.Code != 19 || !strings.Contains(se.Error(), "sqlite:") {
		t.Fatalf("Convert = %#v", conv)
	}
	if Convert(conv) != conv {
		t.Fatal("Convert is not idempotent")
	}
	if Convert(nil) != nil || IsUnique(nil) || IsBusy(errors.New("x")) {
		t.Fatal("nil/plain errors misclassified")
	}
	if !IsBusy(&Error{Code: 5, ExtCode: 5}) || !IsBusy(fmt.Errorf("wrapped: %w", &Error{Code: 6})) {
		t.Fatal("busy not classified")
	}
}

func TestForeignKeyCascade(t *testing.T) {
	p := openTest(t)
	exec(t, p.W, "CREATE TABLE parent(id INTEGER PRIMARY KEY)")
	exec(t, p.W, "CREATE TABLE child(id INTEGER PRIMARY KEY, pid INTEGER NOT NULL REFERENCES parent(id) ON DELETE CASCADE)")
	exec(t, p.W, "INSERT INTO parent VALUES(1)")
	exec(t, p.W, "INSERT INTO child VALUES(1,1),(2,1)")
	if _, err := p.W.Exec("INSERT INTO child VALUES(3,99)"); !IsConstraint(err) {
		t.Fatalf("dangling reference accepted: %v", err)
	}
	exec(t, p.W, "DELETE FROM parent WHERE id=1")
	var n int
	if err := p.R.QueryRow("SELECT COUNT(*) FROM child").Scan(&n); err != nil || n != 0 {
		t.Fatalf("cascade left %d rows (%v)", n, err)
	}
}

func TestWithTx(t *testing.T) {
	ctx := context.Background()
	p := openTest(t)
	exec(t, p.W, "CREATE TABLE t(v INTEGER)")
	count := func() int {
		var n int
		if err := p.R.QueryRow("SELECT COUNT(*) FROM t").Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if err := WithTx(ctx, p.W, func(tx *sql.Tx) error {
		_, err := tx.Exec("INSERT INTO t VALUES(1)")
		return err
	}); err != nil || count() != 1 {
		t.Fatalf("commit failed: %v", err)
	}
	boom := errors.New("boom")
	err := WithTx(ctx, p.W, func(tx *sql.Tx) error {
		if _, err := tx.Exec("INSERT INTO t VALUES(2)"); err != nil {
			return err
		}
		return boom
	})
	if !errors.Is(err, boom) || count() != 1 {
		t.Fatalf("rollback failed: %v count=%d", err, count())
	}
	func() {
		defer func() {
			if r := recover(); r != "panic!" {
				t.Fatalf("panic not re-raised: %v", r)
			}
		}()
		_ = WithTx(ctx, p.W, func(tx *sql.Tx) error {
			_, _ = tx.Exec("INSERT INTO t VALUES(3)")
			panic("panic!")
		})
	}()
	if count() != 1 {
		t.Fatal("panic did not roll back")
	}
	// The writer must still be usable after the panic.
	exec(t, p.W, "INSERT INTO t VALUES(4)")
	// fn that finishes the tx itself: rollback reports ErrTxDone, which is ignored.
	err = WithTx(ctx, p.W, func(tx *sql.Tx) error { _ = tx.Rollback(); return boom })
	if !errors.Is(err, boom) {
		t.Fatalf("got %v", err)
	}
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	if err := WithTx(cctx, p.W, func(*sql.Tx) error { return nil }); err == nil {
		t.Fatal("begin on cancelled context succeeded")
	}
}

func TestCancelLongQuery(t *testing.T) {
	p := openTest(t)
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	start := time.Now()
	var n int64
	err := p.R.QueryRowContext(ctx,
		"WITH RECURSIVE c(x) AS (SELECT 1 UNION ALL SELECT x+1 FROM c) SELECT COUNT(*) FROM c").Scan(&n)
	if err == nil {
		t.Fatal("infinite query returned")
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Fatalf("cancel took %v", d)
	}
	for i := 0; i < DefaultReaders+1; i++ {
		if err := p.R.QueryRow("SELECT 1").Scan(&n); err != nil {
			t.Fatalf("reader unusable after cancel: %v", err)
		}
	}
}

func TestConcurrentWritersReaders(t *testing.T) {
	ctx := context.Background()
	p := openTest(t)
	exec(t, p.W, "CREATE TABLE t(id INTEGER PRIMARY KEY AUTOINCREMENT, w INTEGER)")
	var wg sync.WaitGroup
	errs := make(chan error, 64)
	const perWriter = 50
	for w := 0; w < 8; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			for i := 0; i < perWriter; i++ {
				err := WithTx(ctx, p.W, func(tx *sql.Tx) error {
					_, err := tx.ExecContext(ctx, "INSERT INTO t(w) VALUES(?)", w)
					return err
				})
				if err != nil {
					errs <- err
					return
				}
			}
		}(w)
	}
	for r := 0; r < 4; r++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < perWriter; i++ {
				var n int
				if err := p.R.QueryRowContext(ctx, "SELECT COUNT(*) FROM t").Scan(&n); err != nil {
					errs <- err
					return
				}
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Errorf("concurrent op failed (busy=%v): %v", IsBusy(err), err)
	}
	var n int
	if err := p.R.QueryRow("SELECT COUNT(*) FROM t").Scan(&n); err != nil || n != 8*perWriter {
		t.Fatalf("rows=%d err=%v", n, err)
	}
}

func TestFilePermissions(t *testing.T) {
	path := filepath.Join(t.TempDir(), "perm.db")
	if err := os.WriteFile(path, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	p, err := Open(context.Background(), Options{Path: path})
	if err != nil {
		t.Fatal(err)
	}
	exec(t, p.W, "CREATE TABLE t(x)")
	if err := p.Checkpoint(context.Background()); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{path, path + "-wal", path + "-shm"} {
		st, err := os.Stat(f)
		if err != nil {
			continue // -wal/-shm may be absent
		}
		if m := st.Mode().Perm(); m != 0o600 {
			t.Errorf("%s mode = %o", filepath.Base(f), m)
		}
	}
	if p.Path() != path {
		t.Fatalf("Path() = %q", p.Path())
	}
	if err := p.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestMigrate(t *testing.T) {
	ctx := context.Background()
	p := openTest(t)
	fsys := fstest.MapFS{
		"0001_init.sql":  {Data: []byte("CREATE TABLE a(x INTEGER); CREATE TABLE b(y INTEGER);")},
		"0002_more.sql":  {Data: []byte("ALTER TABLE a ADD COLUMN z TEXT;")},
		"sub/ignored.go": {Data: []byte("x")},
	}
	n, err := Migrate(ctx, p, fsys)
	if err != nil || n != 2 {
		t.Fatalf("Migrate = %d, %v", n, err)
	}
	if n, err := Migrate(ctx, p, fsys); err != nil || n != 0 {
		t.Fatalf("re-run = %d, %v", n, err)
	}
	if v, err := SchemaVersion(ctx, p.W); err != nil || v != 2 {
		t.Fatalf("version = %d, %v", v, err)
	}
	exec(t, p.W, "INSERT INTO a(x,z) VALUES(1,'ok')")

	// A newer schema than the binary knows is refused.
	older := fstest.MapFS{"0001_init.sql": fsys["0001_init.sql"]}
	if _, err := Migrate(ctx, p, older); !errors.Is(err, ErrSchemaTooNew) {
		t.Fatalf("expected ErrSchemaTooNew, got %v", err)
	}
}

func TestMigrateFailureRollsBack(t *testing.T) {
	ctx := context.Background()
	p := openTest(t)
	fsys := fstest.MapFS{
		"0001_init.sql": {Data: []byte("CREATE TABLE a(x);")},
		"0002_bad.sql":  {Data: []byte("CREATE TABLE half(x); THIS IS NOT SQL;")},
	}
	n, err := Migrate(ctx, p, fsys)
	if err == nil || n != 1 {
		t.Fatalf("Migrate = %d, %v", n, err)
	}
	if v, _ := SchemaVersion(ctx, p.W); v != 1 {
		t.Fatalf("version after failure = %d", v)
	}
	var cnt int
	if err := p.R.QueryRow("SELECT COUNT(*) FROM sqlite_schema WHERE name='half'").Scan(&cnt); err != nil || cnt != 0 {
		t.Fatalf("partial migration left table: %d %v", cnt, err)
	}
}

func TestLoadMigrationsErrors(t *testing.T) {
	cases := map[string]fstest.MapFS{
		"bad name": {"init.sql": {Data: []byte("")}},
		"gap":      {"0001_a.sql": {Data: []byte("")}, "0003_c.sql": {Data: []byte("")}},
		"no one":   {"0002_b.sql": {Data: []byte("")}},
	}
	for name, fsys := range cases {
		if _, err := LoadMigrations(fsys); err == nil {
			t.Errorf("%s: expected error", name)
		}
	}
	if _, err := LoadMigrations(os.DirFS(filepath.Join(t.TempDir(), "missing"))); err == nil {
		t.Error("missing dir: expected error")
	}
}

func TestClosedPairErrors(t *testing.T) {
	p, err := Open(context.Background(), Options{Path: filepath.Join(t.TempDir(), "c.db")})
	if err != nil {
		t.Fatal(err)
	}
	if err := p.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := SchemaVersion(context.Background(), p.W); err == nil {
		t.Fatal("SchemaVersion on closed db succeeded")
	}
	if _, err := Migrate(context.Background(), p, fstest.MapFS{"0001_a.sql": {Data: []byte("")}}); err == nil {
		t.Fatal("Migrate on closed db succeeded")
	}
}

func TestOpenFailures(t *testing.T) {
	dir := t.TempDir()
	garbage := filepath.Join(dir, "garbage.db")
	if err := os.WriteFile(garbage, []byte(strings.Repeat("not a database ", 100)), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(context.Background(), Options{Path: garbage}); err == nil {
		t.Error("opened a non-database file")
	}
	if _, err := Open(context.Background(), Options{Path: dir}); err == nil {
		t.Error("opened a directory")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Open(ctx, Options{Path: filepath.Join(dir, "cancel.db")}); err == nil {
		t.Error("opened with a cancelled context")
	}
	if err := fixPerms(filepath.Join(dir, "missing", "x.db")); err != nil {
		t.Errorf("fixPerms on missing files: %v", err)
	}
}
