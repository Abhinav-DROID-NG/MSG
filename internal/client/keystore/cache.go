package keystore

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/Abhinav-DROID-NG/MSG/internal/mcrypto"
	"github.com/Abhinav-DROID-NG/MSG/internal/platform/clock"
)

// CacheTTL is how long an unlock key stays cached.
const CacheTTL = 8 * time.Hour

// ErrLocked means no valid cached unlock key exists.
var ErrLocked = errors.New("keystore is locked")

// RuntimeDir returns the directory for the unlock cache:
// $XDG_RUNTIME_DIR/msg, or a per-user msg-<uid> directory in the OS temp
// directory.
func RuntimeDir(getenv func(string) string) string {
	if d := getenv("XDG_RUNTIME_DIR"); d != "" {
		return filepath.Join(d, "msg")
	}
	return filepath.Join(os.TempDir(), "msg-"+strconv.Itoa(os.Getuid()))
}

// Cache holds the derived keystore key for one data directory.
type Cache struct {
	dir  string
	path string
	clk  clock.Clock
}

// NewCache returns the cache in runtimeDir for the data directory home.
// The file name includes a hash of home so that several data directories
// on one machine do not share a cached key.
func NewCache(runtimeDir, home string, clk clock.Clock) *Cache {
	abs, err := filepath.Abs(home)
	if err != nil {
		abs = home
	}
	sum := sha256.Sum256([]byte(abs))
	return &Cache{dir: runtimeDir, path: filepath.Join(runtimeDir, "key-"+hex.EncodeToString(sum[:8])), clk: clk}
}

// Path returns the cache file path.
func (c *Cache) Path() string { return c.path }

// Put caches key until CacheTTL from now.
func (c *Cache) Put(key []byte) error {
	if err := ensurePrivateDir(c.dir); err != nil {
		return err
	}
	expires := c.clk.Now().Add(CacheTTL).UnixMilli()
	data := []byte(strconv.FormatInt(expires, 10) + " " + hex.EncodeToString(key) + "\n")
	defer mcrypto.Wipe(data)
	return writeFileAtomic(c.path, data)
}

// Get returns the cached key, or ErrLocked if there is none or it expired.
// An expired cache file is deleted.
func (c *Cache) Get() ([]byte, error) {
	data, err := os.ReadFile(c.path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, ErrLocked
	}
	if err != nil {
		return nil, fmt.Errorf("keystore: read unlock cache: %w", err)
	}
	defer mcrypto.Wipe(data)
	expStr, keyHex, ok := strings.Cut(strings.TrimSpace(string(data)), " ")
	exp, err1 := strconv.ParseInt(expStr, 10, 64)
	key, err2 := hex.DecodeString(keyHex)
	if !ok || err1 != nil || err2 != nil || len(key) != mcrypto.KeySize {
		_ = c.Delete()
		return nil, ErrLocked
	}
	if c.clk.Now().UnixMilli() >= exp {
		_ = c.Delete()
		return nil, ErrLocked
	}
	return key, nil
}

// Delete removes the cached key. A missing cache is not an error.
func (c *Cache) Delete() error {
	if err := os.Remove(c.path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("keystore: delete unlock cache: %w", err)
	}
	return nil
}

// ensurePrivateDir creates dir with mode 0700 and refuses a symlink or a
// directory that others can access.
func ensurePrivateDir(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("keystore: create %s: %w", dir, err)
	}
	st, err := os.Lstat(dir)
	if err != nil {
		return fmt.Errorf("keystore: stat %s: %w", dir, err)
	}
	if !st.IsDir() {
		return fmt.Errorf("keystore: %s is not a directory", dir)
	}
	if st.Mode().Perm() != 0o700 {
		if err := os.Chmod(dir, 0o700); err != nil {
			return fmt.Errorf("keystore: chmod %s: %w", dir, err)
		}
	}
	return nil
}
