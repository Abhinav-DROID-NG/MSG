package mcrypto

import (
	"crypto/pbkdf2"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
)

// Password hashing parameters.
const (
	// DefaultIterations is the PBKDF2-HMAC-SHA256 iteration count.
	DefaultIterations = 600_000
	saltBytes         = 16
	hashBytes         = 32
	hashPrefix        = "$pbkdf2-sha256$"
)

// ErrBadHash is returned for a malformed encoded password hash.
var ErrBadHash = errors.New("mcrypto: malformed password hash")

// Hasher hashes and verifies passwords with PBKDF2-HMAC-SHA256.
// Iterations defaults to DefaultIterations; tests may lower it.
type Hasher struct {
	Iterations int
	Rand       io.Reader
}

func (h Hasher) iterations() int {
	if h.Iterations <= 0 {
		return DefaultIterations
	}
	return h.Iterations
}

// Hash returns "$pbkdf2-sha256$i=<iter>$<salt>$<hash>" with unpadded
// standard base64 salt and hash.
func (h Hasher) Hash(password string) (string, error) {
	salt := make([]byte, saltBytes)
	if _, err := io.ReadFull(h.Rand, salt); err != nil {
		return "", fmt.Errorf("mcrypto: salt: %w", err)
	}
	iter := h.iterations()
	dk, err := pbkdf2.Key(sha256.New, password, salt, iter, hashBytes)
	if err != nil {
		return "", err
	}
	enc := base64.RawStdEncoding
	return fmt.Sprintf("%si=%d$%s$%s", hashPrefix, iter, enc.EncodeToString(salt), enc.EncodeToString(dk)), nil
}

// Verify checks password against encoded in constant time. rehash is true
// when the password is correct but was hashed with fewer iterations than h
// uses now.
func (h Hasher) Verify(encoded, password string) (ok, rehash bool, err error) {
	iter, salt, want, err := parseHash(encoded)
	if err != nil {
		return false, false, err
	}
	got, err := pbkdf2.Key(sha256.New, password, salt, iter, len(want))
	if err != nil {
		return false, false, err
	}
	if subtle.ConstantTimeCompare(got, want) != 1 {
		return false, false, nil
	}
	return true, iter < h.iterations(), nil
}

func parseHash(encoded string) (iter int, salt, hash []byte, err error) {
	rest, ok := strings.CutPrefix(encoded, hashPrefix)
	if !ok {
		return 0, nil, nil, ErrBadHash
	}
	parts := strings.Split(rest, "$")
	if len(parts) != 3 || !strings.HasPrefix(parts[0], "i=") {
		return 0, nil, nil, ErrBadHash
	}
	iter, err = strconv.Atoi(parts[0][2:])
	if err != nil || iter < 1 || iter > 100_000_000 {
		return 0, nil, nil, ErrBadHash
	}
	enc := base64.RawStdEncoding
	salt, err1 := enc.DecodeString(parts[1])
	hash, err2 := enc.DecodeString(parts[2])
	if err1 != nil || err2 != nil || len(salt) == 0 || len(hash) == 0 {
		return 0, nil, nil, ErrBadHash
	}
	return iter, salt, hash, nil
}
