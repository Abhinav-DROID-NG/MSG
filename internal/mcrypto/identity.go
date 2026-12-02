package mcrypto

import (
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/Abhinav-DROID-NG/MSG/internal/proto"
)

// Domain-separation labels.
const (
	labelDHKey       = "msg-dhkey-v1"
	labelFingerprint = "msg-fp-v1"
)

// ErrBadBundle is returned for a public bundle with a wrong length or an
// invalid signature.
var ErrBadBundle = errors.New("mcrypto: invalid public key bundle")

// Identity is a user's long-term key pair: an Ed25519 signing key and an
// X25519 key whose public half is signed by the signing key.
type Identity struct {
	signSeed []byte
	sign     ed25519.PrivateKey
	dh       *ecdh.PrivateKey
}

// NewIdentity generates a fresh identity from r.
func NewIdentity(r io.Reader) (*Identity, error) {
	buf := make([]byte, ed25519.SeedSize+KeySize)
	defer Wipe(buf)
	if _, err := io.ReadFull(r, buf); err != nil {
		return nil, fmt.Errorf("mcrypto: identity: %w", err)
	}
	return LoadIdentity(buf[:ed25519.SeedSize], buf[ed25519.SeedSize:])
}

// LoadIdentity rebuilds an identity from its Ed25519 seed and X25519
// private key. The inputs are copied.
func LoadIdentity(signSeed, dhPriv []byte) (*Identity, error) {
	if len(signSeed) != ed25519.SeedSize {
		return nil, errors.New("mcrypto: bad signing seed length")
	}
	dh, err := ecdh.X25519().NewPrivateKey(dhPriv)
	if err != nil {
		return nil, fmt.Errorf("mcrypto: bad dh key: %w", err)
	}
	seed := append([]byte(nil), signSeed...)
	return &Identity{signSeed: seed, sign: ed25519.NewKeyFromSeed(seed), dh: dh}, nil
}

// SignSeed returns a copy of the Ed25519 seed.
func (id *Identity) SignSeed() []byte { return append([]byte(nil), id.signSeed...) }

// DHPrivate returns a copy of the X25519 private key.
func (id *Identity) DHPrivate() []byte { return id.dh.Bytes() }

// Bundle returns the public bundle with the signed X25519 key.
func (id *Identity) Bundle() proto.Bundle {
	dhPub := id.dh.PublicKey().Bytes()
	return proto.Bundle{
		SignPub:  append([]byte(nil), id.sign.Public().(ed25519.PublicKey)...),
		DHPub:    dhPub,
		DHPubSig: ed25519.Sign(id.sign, append([]byte(labelDHKey), dhPub...)),
	}
}

// Wipe zeroes the private key material held by id (best effort; the X25519
// key is held by crypto/ecdh and cannot be cleared).
func (id *Identity) Wipe() {
	Wipe(id.signSeed)
	Wipe(id.sign)
}

// PublicKeys are a verified bundle's parsed keys.
type PublicKeys struct {
	Sign ed25519.PublicKey
	DH   *ecdh.PublicKey
}

// VerifyBundle checks the lengths and the X25519 key signature of b.
func VerifyBundle(b proto.Bundle) (*PublicKeys, error) {
	if len(b.SignPub) != ed25519.PublicKeySize || len(b.DHPub) != proto.KeyBytes ||
		len(b.DHPubSig) != ed25519.SignatureSize {
		return nil, ErrBadBundle
	}
	sign := ed25519.PublicKey(append([]byte(nil), b.SignPub...))
	if !ed25519.Verify(sign, append([]byte(labelDHKey), b.DHPub...), b.DHPubSig) {
		return nil, ErrBadBundle
	}
	dh, err := ecdh.X25519().NewPublicKey(b.DHPub)
	if err != nil {
		return nil, ErrBadBundle
	}
	return &PublicKeys{Sign: sign, DH: dh}, nil
}

// Fingerprint returns the first 16 bytes of
// SHA-256("msg-fp-v1" || sign_pub || dh_pub) as 8 groups of 4 hex digits.
func Fingerprint(b proto.Bundle) string {
	h := sha256.New()
	h.Write([]byte(labelFingerprint))
	h.Write(b.SignPub)
	h.Write(b.DHPub)
	sum := hex.EncodeToString(h.Sum(nil)[:16])
	groups := make([]string, 0, 8)
	for i := 0; i < len(sum); i += 4 {
		groups = append(groups, sum[i:i+4])
	}
	return strings.Join(groups, " ")
}
