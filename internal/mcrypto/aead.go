package mcrypto

import (
	"crypto/aes"
	"crypto/cipher"
	"errors"
	"fmt"
	"io"

	"github.com/Abhinav-DROID-NG/MSG/internal/proto"
)

// KeySize is the size of every symmetric key (AES-256).
const KeySize = 32

// ErrDecrypt is returned when authenticated decryption fails.
var ErrDecrypt = errors.New("mcrypto: decryption failed")

func newGCM(key []byte) (cipher.AEAD, error) {
	if len(key) != KeySize {
		return nil, fmt.Errorf("mcrypto: key must be %d bytes", KeySize)
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

// sealWithNonce encrypts pt and returns nonce || ciphertext.
func sealWithNonce(r io.Reader, key, aad, pt []byte) ([]byte, error) {
	gcm, err := newGCM(key)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, proto.NonceBytes, proto.NonceBytes+len(pt)+proto.TagBytes)
	if _, err := io.ReadFull(r, nonce); err != nil {
		return nil, fmt.Errorf("mcrypto: nonce: %w", err)
	}
	return gcm.Seal(nonce, nonce, pt, aad), nil
}

// openWithNonce reverses sealWithNonce.
func openWithNonce(key, aad, data []byte) ([]byte, error) {
	gcm, err := newGCM(key)
	if err != nil {
		return nil, err
	}
	if len(data) < proto.NonceBytes+proto.TagBytes {
		return nil, ErrDecrypt
	}
	pt, err := gcm.Open(nil, data[:proto.NonceBytes], data[proto.NonceBytes:], aad)
	if err != nil {
		return nil, ErrDecrypt
	}
	return pt, nil
}

// NewKey returns a random 32-byte symmetric key.
func NewKey(r io.Reader) ([]byte, error) {
	k := make([]byte, KeySize)
	if _, err := io.ReadFull(r, k); err != nil {
		return nil, fmt.Errorf("mcrypto: key: %w", err)
	}
	return k, nil
}

// Wipe zeroes b. It is best effort: the Go runtime may have copied the data.
func Wipe(b []byte) { clear(b) }
