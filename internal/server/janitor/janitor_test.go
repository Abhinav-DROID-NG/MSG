package janitor

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Abhinav-DROID-NG/MSG/internal/platform/clock"
	"github.com/Abhinav-DROID-NG/MSG/internal/platform/logging"
	"github.com/Abhinav-DROID-NG/MSG/internal/platform/sqlite"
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
	return p
}

func count(t *testing.T, db *sqlite.Pair, table string) int {
	t.Helper()
	var n int
	if err := db.R.QueryRow("SELECT COUNT(*) FROM " + table).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestRunOnceWithFakeClock(t *testing.T) {
	ctx := context.Background()
	db := openDB(t)
	day := int64(24 * time.Hour / time.Millisecond)
	now := epoch.UnixMilli()
	stmts := []string{
		`INSERT INTO users VALUES ('a','alice','h',x'01',x'02',x'03',0), ('b','bob','h',x'01',x'02',x'03',0)`,
	}
	for _, s := range stmts {
		if _, err := db.W.Exec(s); err != nil {
			t.Fatal(err)
		}
	}
	_, err := db.W.Exec(`INSERT INTO sessions VALUES ('s1','t1','a',0,?,0), ('s2','t2','a',0,?,0)`, now+day, now+31*day)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.W.Exec(`INSERT INTO queue(message_id,sender_id,recipient_id,envelope,queued_at,expires_at)
		VALUES ('m1','a','b',x'00',?,?), ('m2','a','b',x'00',?,?)`, now, now+30*day, now+5*day, now+35*day)
	if err != nil {
		t.Fatal(err)
	}
	clk := clock.NewFake(epoch)
	j := New(NewSQLStore(db), clk, 0, logging.Discard())
	if s, m, err := j.RunOnce(ctx); err != nil || s != 0 || m != 0 {
		t.Fatalf("nothing expired yet: %d %d %v", s, m, err)
	}
	clk.Advance(2 * 24 * time.Hour)
	if s, m, _ := j.RunOnce(ctx); s != 1 || m != 0 {
		t.Fatalf("after 2 days: sessions=%d messages=%d", s, m)
	}
	clk.Advance(30 * 24 * time.Hour)
	if s, m, _ := j.RunOnce(ctx); s != 1 || m != 1 || count(t, db, "queue") != 1 || count(t, db, "sessions") != 0 {
		t.Fatalf("after 32 days: sessions=%d messages=%d", s, m)
	}
}

type countingStore struct {
	mu    sync.Mutex
	runs  int
	fail  error
	calls chan struct{}
}

func (c *countingStore) DeleteExpiredSessions(context.Context, int64) (int64, error) {
	c.mu.Lock()
	c.runs++
	err := c.fail
	c.mu.Unlock()
	c.calls <- struct{}{}
	return 1, err
}

func (c *countingStore) DeleteExpiredMessages(context.Context, int64) (int64, error) { return 2, nil }

func TestRunTicksUntilCancelled(t *testing.T) {
	var logs bytes.Buffer
	log := slog.New(slog.NewTextHandler(&logs, nil))
	st := &countingStore{calls: make(chan struct{}, 10)}
	clk := clock.NewFake(epoch)
	j := New(st, clk, time.Minute, log)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { j.Run(ctx); close(done) }()
	<-st.calls // immediate run
	for clk.Waiters() == 0 {
		time.Sleep(time.Millisecond)
	}
	st.mu.Lock()
	st.fail = errors.New("db down")
	st.mu.Unlock()
	clk.Advance(time.Minute)
	<-st.calls
	cancel()
	<-done
	out := logs.String()
	if !strings.Contains(out, "sessions=1 messages=2") || !strings.Contains(out, "db down") {
		t.Fatalf("logs:\n%s", out)
	}
}

func TestStoreErrors(t *testing.T) {
	db := openDB(t)
	_ = db.Close()
	j := New(NewSQLStore(db), clock.NewFake(epoch), time.Minute, logging.Discard())
	if _, _, err := j.RunOnce(context.Background()); err == nil {
		t.Fatal("RunOnce on closed db succeeded")
	}
	st := &countingStore{calls: make(chan struct{}, 1)}
	j = New(&msgErrStore{st}, clock.NewFake(epoch), time.Minute, logging.Discard())
	if s, _, err := j.RunOnce(context.Background()); err == nil || s != 1 {
		t.Fatalf("message delete error: %d %v", s, err)
	}
}

type msgErrStore struct{ *countingStore }

func (msgErrStore) DeleteExpiredMessages(context.Context, int64) (int64, error) {
	return 0, errors.New("boom")
}
