package sqlite

import (
	"context"
	"database/sql"
	"errors"
)

// WithTx runs fn inside a transaction on db. The transaction is committed if
// fn returns nil and rolled back otherwise. If fn panics, the transaction is
// rolled back and the panic is re-raised.
func WithTx(ctx context.Context, db *sql.DB, fn func(tx *sql.Tx) error) (err error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return Convert(err)
	}
	defer func() {
		if p := recover(); p != nil {
			_ = tx.Rollback()
			panic(p)
		}
	}()
	if err := fn(tx); err != nil {
		if rbErr := tx.Rollback(); rbErr != nil && !errors.Is(rbErr, sql.ErrTxDone) {
			return errors.Join(Convert(err), Convert(rbErr))
		}
		return Convert(err)
	}
	return Convert(tx.Commit())
}
