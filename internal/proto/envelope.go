package proto

import "bytes"

// Fixed sizes of binary envelope fields.
const (
	KeyBytes       = 32 // X25519 public key
	NonceBytes     = 12 // AES-GCM nonce
	SignatureBytes = 64 // Ed25519 signature
	TagBytes       = 16 // AES-GCM tag
	PadBlock       = 256
)

// Envelope is one sealed message. Binary fields are standard base64 in JSON.
// The relay reads only V, MID, From and To; everything else is opaque to it.
type Envelope struct {
	V    int    `json:"v"`
	MID  string `json:"mid"`  // random 128-bit hex message ID
	From string `json:"from"` // sender user ID
	To   string `json:"to"`   // recipient user ID
	TS   int64  `json:"ts"`   // sender clock, unix milliseconds
	EPK  []byte `json:"epk"`  // ephemeral X25519 public key
	N    []byte `json:"n"`    // AES-GCM nonce
	CT   []byte `json:"ct"`   // AES-GCM ciphertext of the padded payload
	Sig  []byte `json:"sig"`  // Ed25519 signature by the sender
}

// Validate checks the structure of an envelope (not its cryptography).
func (e *Envelope) Validate() error {
	switch {
	case e.V != Version:
		return Invalidf("unsupported envelope version %d", e.V)
	case !ValidID(e.MID):
		return Invalidf("invalid message id")
	case !ValidID(e.From) || !ValidID(e.To):
		return Invalidf("invalid sender or recipient id")
	case e.From == e.To:
		return Invalidf("sender and recipient are the same")
	case e.TS <= 0:
		return Invalidf("invalid timestamp")
	case len(e.EPK) != KeyBytes || len(e.N) != NonceBytes || len(e.Sig) != SignatureBytes:
		return Invalidf("invalid key, nonce or signature length")
	case len(e.CT) < PadBlock+TagBytes || (len(e.CT)-TagBytes)%PadBlock != 0:
		return Invalidf("invalid ciphertext length")
	}
	return nil
}

// DecodeEnvelope strictly decodes and validates envelope JSON.
func DecodeEnvelope(data []byte) (*Envelope, error) {
	if len(data) > MaxEnvelopeBytes {
		return nil, ErrTooLarge
	}
	var e Envelope
	if err := DecodeStrict(bytes.NewReader(data), &e); err != nil {
		return nil, err
	}
	if err := e.Validate(); err != nil {
		return nil, err
	}
	return &e, nil
}

// Encode returns the envelope's JSON encoding.
func (e *Envelope) Encode() ([]byte, error) { return Marshal(e) }
