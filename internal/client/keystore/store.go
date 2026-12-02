package keystore

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/Abhinav-DROID-NG/MSG/internal/mcrypto"
)

// FileName is the keystore file inside the data directory.
const FileName = "keystore.json"

// ErrNoKeystore means the data directory has no keystore.
var ErrNoKeystore = errors.New("no keystore found")

// Store reads and writes keystore.json in one data directory.
type Store struct{ path string }

// NewStore returns the store for the data directory home.
func NewStore(home string) *Store { return &Store{path: filepath.Join(home, FileName)} }

// Path returns the keystore file path.
func (s *Store) Path() string { return s.path }

// Exists reports whether the keystore file exists.
func (s *Store) Exists() bool {
	_, err := os.Stat(s.path)
	return err == nil
}

// Load reads and parses the keystore.
func (s *Store) Load() (*mcrypto.Keystore, error) {
	data, err := os.ReadFile(s.path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, ErrNoKeystore
	}
	if err != nil {
		return nil, fmt.Errorf("keystore: read: %w", err)
	}
	return mcrypto.ParseKeystore(data)
}

// Save writes the keystore atomically with mode 0600.
func (s *Store) Save(ks *mcrypto.Keystore) error {
	data, err := ks.Marshal()
	if err != nil {
		return err
	}
	return writeFileAtomic(s.path, data)
}

// Remove deletes the keystore file. A missing file is not an error.
func (s *Store) Remove() error {
	if err := os.Remove(s.path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("keystore: remove: %w", err)
	}
	return nil
}

// Unlock loads the keystore and opens its secrets with key.
func (s *Store) Unlock(key []byte) (*mcrypto.Keystore, mcrypto.Secrets, error) {
	ks, err := s.Load()
	if err != nil {
		return nil, mcrypto.Secrets{}, err
	}
	sec, err := mcrypto.OpenSecrets(key, ks.Sealed)
	if err != nil {
		return nil, mcrypto.Secrets{}, err
	}
	return ks, sec, nil
}

// Reseal encrypts secrets under key into ks and saves it.
func (s *Store) Reseal(r io.Reader, key []byte, ks *mcrypto.Keystore, secrets mcrypto.Secrets) error {
	sealed, err := mcrypto.SealSecrets(r, key, secrets)
	if err != nil {
		return err
	}
	ks.Sealed = sealed
	return s.Save(ks)
}

// writeFileAtomic writes data to a temporary 0600 file in the same
// directory, syncs it and renames it over path.
func writeFileAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	f, err := os.CreateTemp(dir, ".tmp-"+filepath.Base(path)+"-*")
	if err != nil {
		return fmt.Errorf("keystore: write: %w", err)
	}
	tmp := f.Name()
	defer os.Remove(tmp) // no-op after a successful rename
	if err := f.Chmod(0o600); err != nil {
		_ = f.Close()
		return fmt.Errorf("keystore: write: %w", err)
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return fmt.Errorf("keystore: write: %w", err)
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return fmt.Errorf("keystore: write: %w", err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("keystore: write: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		return fmt.Errorf("keystore: write: %w", err)
	}
	return nil
}
