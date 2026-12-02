package mcrypto

import (
	"bytes"
	"crypto/pbkdf2"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"github.com/Abhinav-DROID-NG/MSG/internal/proto"
)

// Keystore constants.
const (
	KeystoreVersion = 1
	KDFAlg          = "pbkdf2-sha256"
	keystoreAAD     = "msg-keystore-v1"
)

// ErrWrongPassword is returned when the keystore cannot be unlocked.
var ErrWrongPassword = errors.New("mcrypto: wrong password or corrupted keystore")

// KDFParams are the keystore key-derivation parameters.
type KDFParams struct {
	Alg  string `json:"alg"`
	Iter int    `json:"iter"`
	Salt []byte `json:"salt"`
}

// Profile is the non-secret part of a keystore, stored in the clear.
type Profile struct {
	Username  string `json:"username"`
	UserID    string `json:"user_id"`
	ServerURL string `json:"server_url"`
}

// Keystore is the keystore.json file: the sealed secrets plus the profile.
type Keystore struct {
	V       int       `json:"v"`
	KDF     KDFParams `json:"kdf"`
	Sealed  []byte    `json:"sealed"`
	Profile Profile   `json:"profile"`
}

// Secrets are the sealed contents of a keystore.
type Secrets struct {
	SignSeed []byte `json:"sign_seed"`
	DHPriv   []byte `json:"dh_priv"`
	LocalKey []byte `json:"local_key"`
	Token    string `json:"token"`
}

// Wipe zeroes the key material in s and clears the token.
func (s *Secrets) Wipe() {
	Wipe(s.SignSeed)
	Wipe(s.DHPriv)
	Wipe(s.LocalKey)
	s.Token = ""
}

// NewKDFParams returns fresh parameters with a random salt. iter <= 0 means
// DefaultIterations.
func NewKDFParams(r io.Reader, iter int) (KDFParams, error) {
	if iter <= 0 {
		iter = DefaultIterations
	}
	salt := make([]byte, saltBytes)
	if _, err := io.ReadFull(r, salt); err != nil {
		return KDFParams{}, fmt.Errorf("mcrypto: salt: %w", err)
	}
	return KDFParams{Alg: KDFAlg, Iter: iter, Salt: salt}, nil
}

// DeriveKeystoreKey derives the 32-byte keystore key from password.
func DeriveKeystoreKey(password string, p KDFParams) ([]byte, error) {
	if p.Alg != KDFAlg || p.Iter < 1 || len(p.Salt) == 0 {
		return nil, errors.New("mcrypto: unsupported keystore kdf parameters")
	}
	return pbkdf2.Key(sha256.New, password, p.Salt, p.Iter, KeySize)
}

// SealSecrets encrypts s under key for storage in Keystore.Sealed.
func SealSecrets(r io.Reader, key []byte, s Secrets) ([]byte, error) {
	pt, err := json.Marshal(s)
	if err != nil {
		return nil, err
	}
	defer Wipe(pt)
	return sealWithNonce(r, key, []byte(keystoreAAD), pt)
}

// OpenSecrets decrypts Keystore.Sealed. A wrong key returns ErrWrongPassword.
func OpenSecrets(key, sealed []byte) (Secrets, error) {
	pt, err := openWithNonce(key, []byte(keystoreAAD), sealed)
	if err != nil {
		return Secrets{}, ErrWrongPassword
	}
	defer Wipe(pt)
	var s Secrets
	if err := json.Unmarshal(pt, &s); err != nil {
		return Secrets{}, ErrWrongPassword
	}
	return s, nil
}

// ParseKeystore strictly decodes keystore.json.
func ParseKeystore(data []byte) (*Keystore, error) {
	var ks Keystore
	if err := proto.DecodeStrict(bytes.NewReader(data), &ks); err != nil {
		return nil, fmt.Errorf("mcrypto: keystore: %w", err)
	}
	if ks.V != KeystoreVersion {
		return nil, fmt.Errorf("mcrypto: unsupported keystore version %d", ks.V)
	}
	return &ks, nil
}

// Marshal encodes the keystore as indented JSON.
func (ks *Keystore) Marshal() ([]byte, error) { return json.MarshalIndent(ks, "", "  ") }
