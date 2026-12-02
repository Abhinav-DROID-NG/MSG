package proto

import (
	"encoding/json"
	"unicode/utf8"
)

// Payload kinds. A client that meets an unknown kind shows
// UnsupportedText instead of failing, so new kinds can be added later.
const (
	KindText = "text"
	// UnsupportedText is displayed for payload kinds this client does not know.
	UnsupportedText = "[unsupported message type]"
)

// Payload is the JSON inside an envelope's ciphertext.
type Payload struct {
	K string `json:"k"`
	T string `json:"t,omitempty"`
}

// ValidateText checks that s is non-empty, valid UTF-8 and at most
// MaxTextBytes long.
func ValidateText(s string) error {
	switch {
	case s == "":
		return Invalidf("message is empty")
	case len(s) > MaxTextBytes:
		return Invalidf("message is longer than %d bytes", MaxTextBytes)
	case !utf8.ValidString(s):
		return Invalidf("message is not valid UTF-8")
	}
	return nil
}

// EncodeText builds the payload bytes for a text message.
func EncodeText(s string) ([]byte, error) {
	if err := ValidateText(s); err != nil {
		return nil, err
	}
	b, err := Marshal(Payload{K: KindText, T: s})
	if err != nil {
		return nil, err
	}
	if len(b) > MaxPayloadBytes {
		return nil, Invalidf("message is too large once encoded")
	}
	return b, nil
}

// DecodePayload parses payload bytes. Unknown fields are allowed so that
// newer clients can extend payloads. It returns the text to display: the
// message for KindText and UnsupportedText for unknown kinds.
func DecodePayload(b []byte) (Payload, string, error) {
	var p Payload
	if err := json.Unmarshal(b, &p); err != nil {
		return Payload{}, "", Invalidf("malformed payload")
	}
	if p.K == "" {
		return Payload{}, "", Invalidf("payload has no kind")
	}
	if p.K != KindText {
		return p, UnsupportedText, nil
	}
	if err := ValidateText(p.T); err != nil {
		return Payload{}, "", err
	}
	return p, p.T, nil
}
