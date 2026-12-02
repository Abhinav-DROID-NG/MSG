package mcrypto

import (
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/hkdf"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"

	"github.com/Abhinav-DROID-NG/MSG/internal/proto"
)

// Envelope labels.
const (
	labelAAD      = "msg-aad-v1"
	labelEnvelope = "msg-envelope-v1"
	labelHKDF     = "msg/v1/msg"
)

// ErrOpen is the single error returned for any envelope that fails to open.
var ErrOpen = errors.New("mcrypto: cannot open envelope")

// Peer is the other party of an envelope: their user ID and verified keys.
type Peer struct {
	ID   string
	Keys *PublicKeys
}

// Seal encrypts payload from sender (user senderID) to recipient. mid is
// the message ID and ts the send time in unix milliseconds.
func Seal(r io.Reader, sender *Identity, senderID string, recipient Peer, mid string, ts int64, payload []byte) (*proto.Envelope, error) {
	padded, err := Pad(payload)
	if err != nil {
		return nil, err
	}
	defer Wipe(padded)
	ephBytes := make([]byte, KeySize)
	defer Wipe(ephBytes)
	if _, err := io.ReadFull(r, ephBytes); err != nil {
		return nil, fmt.Errorf("mcrypto: ephemeral key: %w", err)
	}
	eph, err := ecdh.X25519().NewPrivateKey(ephBytes)
	if err != nil {
		return nil, err
	}
	epub := eph.PublicKey().Bytes()
	// s1 = ECDH(e, recipient_dh), s2 = ECDH(sender_dh, recipient_dh)
	s1, s2, err := sharedSecrets(eph, recipient.Keys.DH, sender.dh, recipient.Keys.DH)
	if err != nil {
		return nil, fmt.Errorf("mcrypto: key agreement: %w", err)
	}
	key, err := deriveKey(s1, s2, epub, recipient.Keys.DH.Bytes(), sender.dh.PublicKey().Bytes())
	Wipe(s1)
	Wipe(s2)
	if err != nil {
		return nil, err
	}
	defer Wipe(key)
	env := &proto.Envelope{V: proto.Version, MID: mid, From: senderID, To: recipient.ID, TS: ts, EPK: epub}
	sealed, err := sealWithNonce(r, key, aad(env), padded)
	if err != nil {
		return nil, err
	}
	env.N, env.CT = sealed[:proto.NonceBytes], sealed[proto.NonceBytes:]
	env.Sig = ed25519.Sign(sender.sign, signedBytes(env))
	if err := env.Validate(); err != nil {
		return nil, err
	}
	return env, nil
}

// Open verifies env against the sender's pinned keys, checks it is addressed
// to localID and returns the payload. Every failure returns ErrOpen.
func Open(local *Identity, localID string, sender Peer, env *proto.Envelope) ([]byte, error) {
	if env == nil || sender.Keys == nil || env.Validate() != nil || env.From != sender.ID {
		return nil, ErrOpen
	}
	if !ed25519.Verify(sender.Keys.Sign, signedBytes(env), env.Sig) {
		return nil, ErrOpen
	}
	if env.To != localID {
		return nil, ErrOpen
	}
	epub, err := ecdh.X25519().NewPublicKey(env.EPK)
	if err != nil {
		return nil, ErrOpen
	}
	// The same secrets from the recipient's side.
	s1, s2, err := sharedSecrets(local.dh, epub, local.dh, sender.Keys.DH)
	if err != nil {
		return nil, ErrOpen
	}
	key, err := deriveKey(s1, s2, env.EPK, local.dh.PublicKey().Bytes(), sender.Keys.DH.Bytes())
	Wipe(s1)
	Wipe(s2)
	if err != nil {
		return nil, ErrOpen
	}
	defer Wipe(key)
	padded, err := openWithNonce(key, aad(env), append(append([]byte(nil), env.N...), env.CT...))
	if err != nil {
		return nil, ErrOpen
	}
	defer Wipe(padded)
	p, err := Unpad(padded)
	if err != nil {
		return nil, ErrOpen
	}
	return append([]byte(nil), p...), nil
}

// deriveKey returns HKDF-SHA256(ikm = s1 || s2, salt = epub || recipientDH,
// info = "msg/v1/msg" || senderDH), 32 bytes.
func deriveKey(s1, s2, epub, recipientDH, senderDH []byte) ([]byte, error) {
	ikm := append(append([]byte(nil), s1...), s2...)
	defer Wipe(ikm)
	salt := append(append([]byte(nil), epub...), recipientDH...)
	return hkdf.Key(sha256.New, ikm, salt, labelHKDF+string(senderDH), KeySize)
}

// sharedSecrets computes ECDH(a1, b1) and ECDH(a2, b2).
func sharedSecrets(a1 *ecdh.PrivateKey, b1 *ecdh.PublicKey, a2 *ecdh.PrivateKey, b2 *ecdh.PublicKey) (s1, s2 []byte, err error) {
	if s1, err = a1.ECDH(b1); err != nil {
		return nil, nil, err
	}
	if s2, err = a2.ECDH(b2); err != nil {
		Wipe(s1)
		return nil, nil, err
	}
	return s1, s2, nil
}

func aad(e *proto.Envelope) []byte {
	return LP([]byte(labelAAD), []byte(e.MID), []byte(e.From), []byte(e.To), u64(e.TS), e.EPK)
}

func signedBytes(e *proto.Envelope) []byte {
	return LP([]byte(labelEnvelope), []byte(e.MID), []byte(e.From), []byte(e.To), u64(e.TS), e.EPK, e.N, e.CT)
}
