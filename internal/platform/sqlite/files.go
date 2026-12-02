package sqlite

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
)

// fileMode is the permission used for the database and its -wal/-shm files.
const fileMode = 0o600

// ensureFile creates path with mode 0600 if it does not exist and tightens
// the mode of an existing file.
func ensureFile(path string) error {
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, fileMode)
	if err != nil {
		return fmt.Errorf("sqlite: create database file: %w", err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("sqlite: create database file: %w", err)
	}
	return fixPerms(path)
}

// fixPerms sets mode 0600 on the database file and its WAL companions when
// they exist.
func fixPerms(path string) error {
	for _, p := range []string{path, path + "-wal", path + "-shm"} {
		if err := os.Chmod(p, fileMode); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("sqlite: set file mode: %w", err)
		}
	}
	return nil
}
