package proto

import (
	"encoding/hex"
	"fmt"
	"io"
)

// IDBytes is the size of every random ID (users, sessions, messages).
const IDBytes = 16

// NewID returns a random 128-bit ID as 32 lowercase hex characters.
func NewID(r io.Reader) (string, error) {
	var b [IDBytes]byte
	if _, err := io.ReadFull(r, b[:]); err != nil {
		return "", fmt.Errorf("proto: generate id: %w", err)
	}
	return hex.EncodeToString(b[:]), nil
}

// ValidID reports whether s is 32 lowercase hex characters.
func ValidID(s string) bool {
	if len(s) != 2*IDBytes {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}
