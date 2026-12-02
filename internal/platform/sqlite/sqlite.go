package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	_ "modernc.org/sqlite" // registers the "sqlite" database/sql driver
)

// Synchronous modes accepted in Options.Synchronous.
const (
	SyncFull   = "FULL"
	SyncNormal = "NORMAL"
	SyncExtra  = "EXTRA"
)

// DefaultReaders is the reader pool size used when Options.Readers is zero.
const DefaultReaders = 4

const (
	busyTimeoutMS    = 5000
	journalSizeLimit = 67108864
	closeTimeout     = 10 * time.Second
)

// Options configures Open.
type Options struct {
	Path        string // database file path; the parent directory must exist
	Synchronous string // SyncFull (default), SyncNormal or SyncExtra
	Readers     int    // size of the read-only pool; DefaultReaders if zero
}

// Pair is an open database: a single writer connection and a read-only pool.
// Use W for anything that writes and R for queries.
type Pair struct {
	W    *sql.DB
	R    *sql.DB
	path string
}

// Path returns the database file path.
func (p *Pair) Path() string { return p.path }

// syncValue maps a synchronous mode name to the value PRAGMA synchronous
// reports, or -1 if the name is not accepted.
func syncValue(mode string) int {
	switch mode {
	case SyncNormal:
		return 1
	case SyncFull:
		return 2
	case SyncExtra:
		return 3
	}
	return -1
}

// Open creates (mode 0600) or opens the database at opts.Path, applies and
// verifies the pragmas, and checks the SQLite version.
func Open(ctx context.Context, opts Options) (*Pair, error) {
	if err := normalize(&opts); err != nil {
		return nil, err
	}
	if err := ensureFile(opts.Path); err != nil {
		return nil, err
	}
	w, err := openDB(ctx, opts, true)
	if err != nil {
		return nil, err
	}
	r, err := openDB(ctx, opts, false)
	if err != nil {
		_ = w.Close()
		return nil, err
	}
	p := &Pair{W: w, R: r, path: opts.Path}
	if err := fixPerms(opts.Path); err != nil {
		_ = errors.Join(r.Close(), w.Close())
		return nil, err
	}
	return p, nil
}

func normalize(opts *Options) error {
	if opts.Path == "" {
		return errors.New("sqlite: empty database path")
	}
	if strings.ContainsAny(opts.Path, "?#") {
		return errors.New("sqlite: database path must not contain '?' or '#'")
	}
	if opts.Synchronous == "" {
		opts.Synchronous = SyncFull
	}
	opts.Synchronous = strings.ToUpper(opts.Synchronous)
	if syncValue(opts.Synchronous) < 0 {
		return fmt.Errorf("sqlite: invalid synchronous mode %q", opts.Synchronous)
	}
	if opts.Readers <= 0 {
		opts.Readers = DefaultReaders
	}
	return nil
}

// dsn builds the driver connection string for the writer or a reader.
func dsn(opts Options, writer bool) string {
	pragmas := []string{
		"foreign_keys(1)",
		"busy_timeout(" + strconv.Itoa(busyTimeoutMS) + ")",
		"synchronous(" + opts.Synchronous + ")",
		"trusted_schema(0)",
		"secure_delete(FAST)",
		"temp_store(MEMORY)",
		"journal_size_limit(" + strconv.Itoa(journalSizeLimit) + ")",
	}
	q := url.Values{}
	if writer {
		pragmas = append([]string{"journal_mode(WAL)"}, pragmas...)
		q.Set("_txlock", "immediate")
	} else {
		pragmas = append(pragmas, "query_only(1)")
		q.Set("_txlock", "deferred")
	}
	q["_pragma"] = pragmas
	return "file:" + opts.Path + "?" + q.Encode()
}

func openDB(ctx context.Context, opts Options, writer bool) (*sql.DB, error) {
	db, err := sql.Open("sqlite", dsn(opts, writer))
	if err != nil {
		return nil, fmt.Errorf("sqlite: open: %w", Convert(err))
	}
	n := opts.Readers
	if writer {
		n = 1
	}
	db.SetMaxOpenConns(n)
	db.SetMaxIdleConns(n)
	db.SetConnMaxLifetime(0)
	if err := verify(ctx, db, opts, writer); err != nil {
		_ = db.Close()
		return nil, err
	}
	return db, nil
}

// verify checks the library version and reads every pragma back.
func verify(ctx context.Context, db *sql.DB, opts Options, writer bool) error {
	conn, err := db.Conn(ctx)
	if err != nil {
		return fmt.Errorf("sqlite: connect: %w", Convert(err))
	}
	defer conn.Close()
	var version string
	if err := conn.QueryRowContext(ctx, "SELECT sqlite_version()").Scan(&version); err != nil {
		return fmt.Errorf("sqlite: read version: %w", Convert(err))
	}
	if !versionAtLeast(version, 3, 35) {
		return fmt.Errorf("%w: have %s", ErrTooOld, version)
	}
	want := map[string]string{
		"foreign_keys":       "1",
		"busy_timeout":       strconv.Itoa(busyTimeoutMS),
		"synchronous":        strconv.Itoa(syncValue(opts.Synchronous)),
		"trusted_schema":     "0",
		"secure_delete":      "2",
		"temp_store":         "2",
		"journal_size_limit": strconv.Itoa(journalSizeLimit),
	}
	if writer {
		want["journal_mode"] = "wal"
	} else {
		want["query_only"] = "1"
	}
	for name, expected := range want {
		var got string
		if err := conn.QueryRowContext(ctx, "PRAGMA "+name).Scan(&got); err != nil {
			return fmt.Errorf("sqlite: read pragma %s: %w", name, Convert(err))
		}
		if !strings.EqualFold(got, expected) {
			return fmt.Errorf("%w: %s = %s, want %s", ErrPragma, name, got, expected)
		}
	}
	return nil
}

// versionAtLeast reports whether a dotted version string is >= major.minor.
func versionAtLeast(v string, major, minor int) bool {
	parts := strings.SplitN(v, ".", 3)
	if len(parts) < 2 {
		return false
	}
	ma, err1 := strconv.Atoi(parts[0])
	mi, err2 := strconv.Atoi(parts[1])
	if err1 != nil || err2 != nil {
		return false
	}
	return ma > major || (ma == major && mi >= minor)
}

// Close optimizes and checkpoints the database, then closes both pools.
func (p *Pair) Close() error {
	ctx, cancel := context.WithTimeout(context.Background(), closeTimeout)
	defer cancel()
	errR := p.R.Close()
	_, errO := p.W.ExecContext(ctx, "PRAGMA optimize")
	_, errC := p.W.ExecContext(ctx, "PRAGMA wal_checkpoint(TRUNCATE)")
	errW := p.W.Close()
	return errors.Join(errR, Convert(errO), Convert(errC), errW)
}

// Checkpoint runs a TRUNCATE WAL checkpoint on the writer.
func (p *Pair) Checkpoint(ctx context.Context) error {
	_, err := p.W.ExecContext(ctx, "PRAGMA wal_checkpoint(TRUNCATE)")
	return Convert(err)
}
