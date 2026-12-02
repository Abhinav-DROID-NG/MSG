package server

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"net"

	"github.com/Abhinav-DROID-NG/MSG/internal/platform/clock"
	"github.com/Abhinav-DROID-NG/MSG/internal/platform/sqlite"
	"github.com/Abhinav-DROID-NG/MSG/internal/server/migrations"
)

// OpenDB opens the relay database and applies pending migrations. It
// returns the number of migrations applied.
func OpenDB(ctx context.Context, path string) (*sqlite.Pair, int, error) {
	db, err := sqlite.Open(ctx, sqlite.Options{Path: path})
	if err != nil {
		return nil, 0, err
	}
	n, err := sqlite.Migrate(ctx, db, migrations.FS())
	if err != nil {
		_ = db.Close()
		return nil, n, err
	}
	return db, n, nil
}

// MigrateDB applies pending migrations to the database at path and reports
// how many were applied and the resulting schema version.
func MigrateDB(ctx context.Context, path string) (applied, version int, err error) {
	db, applied, err := OpenDB(ctx, path)
	if err != nil {
		return applied, 0, err
	}
	version, err = sqlite.SchemaVersion(ctx, db.W)
	return applied, version, errors.Join(err, db.Close())
}

// Run opens the database, serves until ctx is cancelled, then checkpoints
// and closes the database.
func Run(ctx context.Context, cfg Config, log *slog.Logger) error {
	db, applied, err := OpenDB(ctx, cfg.DBPath)
	if err != nil {
		return fmt.Errorf("open database: %w", err)
	}
	if applied > 0 {
		log.Info("applied migrations", "count", applied)
	}
	app, err := New(cfg, Deps{DB: db, Clock: clock.Real{}, Rand: rand.Reader, Logger: log})
	if err != nil {
		return errors.Join(err, db.Close())
	}
	ln, err := (&net.ListenConfig{}).Listen(ctx, "tcp", cfg.Listen)
	if err != nil {
		return errors.Join(fmt.Errorf("listen: %w", err), db.Close())
	}
	serveErr := app.Serve(ctx, ln)
	closeErr := db.Close() // runs PRAGMA optimize and a TRUNCATE checkpoint
	log.Info("stopped")
	return errors.Join(serveErr, closeErr)
}
