package proto

import (
	"regexp"
	"strings"
)

// Password length limits, in bytes.
const (
	MinPasswordBytes = 10
	MaxPasswordBytes = 128
)

var usernameRE = regexp.MustCompile(`^[a-z][a-z0-9_]{2,31}$`)

// NormalizeUsername lowercases and trims a username.
func NormalizeUsername(s string) string { return strings.ToLower(strings.TrimSpace(s)) }

// ValidateUsername normalizes a username and checks it against
// ^[a-z][a-z0-9_]{2,31}$. It returns the normalized form.
func ValidateUsername(s string) (string, error) {
	u := NormalizeUsername(s)
	if !usernameRE.MatchString(u) {
		return "", Invalidf("username must be 3-32 characters: a letter, then letters, digits or _")
	}
	return u, nil
}

// ValidatePassword checks length (10-128 bytes) and that the password is not
// the username.
func ValidatePassword(password, username string) error {
	if len(password) < MinPasswordBytes || len(password) > MaxPasswordBytes {
		return Invalidf("password must be %d-%d bytes", MinPasswordBytes, MaxPasswordBytes)
	}
	if strings.EqualFold(strings.TrimSpace(password), NormalizeUsername(username)) {
		return Invalidf("password must not equal the username")
	}
	return nil
}
