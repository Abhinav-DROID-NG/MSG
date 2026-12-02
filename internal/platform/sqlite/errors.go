package sqlite

import (
	"errors"
	"fmt"

	msqlite "modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

// ErrSchemaTooNew is returned by Migrate when the database has migrations
// applied that this binary does not know about.
var ErrSchemaTooNew = errors.New("sqlite: database schema is newer than this binary")

// ErrTooOld is returned by Open when the SQLite library is older than 3.35.
var ErrTooOld = errors.New("sqlite: library version too old (need >= 3.35 for RETURNING)")

// ErrPragma is returned by Open when a pragma did not take effect.
var ErrPragma = errors.New("sqlite: pragma did not take effect")

// Error is a driver error converted into a driver-independent form.
type Error struct {
	Code    int    // primary result code, e.g. SQLITE_CONSTRAINT
	ExtCode int    // extended result code, e.g. SQLITE_CONSTRAINT_UNIQUE
	Msg     string // driver message; never contains bound parameter values
}

// Error implements the error interface.
func (e *Error) Error() string { return fmt.Sprintf("sqlite: %s (code %d)", e.Msg, e.ExtCode) }

// Convert turns a driver error into *Error. Other errors (including nil) are
// returned unchanged.
func Convert(err error) error {
	if err == nil {
		return nil
	}
	var se *Error
	if errors.As(err, &se) {
		return err
	}
	var de *msqlite.Error
	if errors.As(err, &de) {
		code := de.Code()
		return &Error{Code: code & 0xff, ExtCode: code, Msg: de.Error()}
	}
	return err
}

func asError(err error) (*Error, bool) {
	var se *Error
	if errors.As(Convert(err), &se) {
		return se, true
	}
	return nil, false
}

// IsUnique reports whether err is a UNIQUE or PRIMARY KEY constraint violation.
func IsUnique(err error) bool {
	se, ok := asError(err)
	return ok && (se.ExtCode == sqlite3.SQLITE_CONSTRAINT_UNIQUE ||
		se.ExtCode == sqlite3.SQLITE_CONSTRAINT_PRIMARYKEY)
}

// IsConstraint reports whether err is any constraint violation.
func IsConstraint(err error) bool {
	se, ok := asError(err)
	return ok && se.Code == sqlite3.SQLITE_CONSTRAINT
}

// IsBusy reports whether err is SQLITE_BUSY or SQLITE_LOCKED.
func IsBusy(err error) bool {
	se, ok := asError(err)
	return ok && (se.Code == sqlite3.SQLITE_BUSY || se.Code == sqlite3.SQLITE_LOCKED)
}
