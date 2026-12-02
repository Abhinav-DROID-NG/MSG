package proto

import (
	"bytes"
	"crypto/rand"
	"errors"
	"fmt"
	"strings"
	"testing"
	"testing/iotest"
)

func validEnvelope() *Envelope {
	return &Envelope{
		V: Version, MID: strings.Repeat("a", 32), From: strings.Repeat("b", 32), To: strings.Repeat("c", 32),
		TS: 1700000000000, EPK: make([]byte, KeyBytes), N: make([]byte, NonceBytes),
		CT: make([]byte, PadBlock+TagBytes), Sig: make([]byte, SignatureBytes),
	}
}

func TestEnvelopeValidate(t *testing.T) {
	if err := validEnvelope().Validate(); err != nil {
		t.Fatalf("valid envelope rejected: %v", err)
	}
	mutations := map[string]func(*Envelope){
		"version":   func(e *Envelope) { e.V = 2 },
		"mid":       func(e *Envelope) { e.MID = "xyz" },
		"from":      func(e *Envelope) { e.From = "B" + e.From[1:] },
		"to":        func(e *Envelope) { e.To = "" },
		"self":      func(e *Envelope) { e.To = e.From },
		"ts":        func(e *Envelope) { e.TS = 0 },
		"epk":       func(e *Envelope) { e.EPK = e.EPK[:31] },
		"nonce":     func(e *Envelope) { e.N = nil },
		"sig":       func(e *Envelope) { e.Sig = append(e.Sig, 0) },
		"ct short":  func(e *Envelope) { e.CT = e.CT[:10] },
		"ct blocks": func(e *Envelope) { e.CT = append(e.CT, 1) },
	}
	for name, mutate := range mutations {
		e := validEnvelope()
		mutate(e)
		if err := e.Validate(); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: got %v", name, err)
		}
	}
}

func TestEnvelopeEncodeDecode(t *testing.T) {
	e := validEnvelope()
	b, err := e.Encode()
	if err != nil {
		t.Fatal(err)
	}
	got, err := DecodeEnvelope(b)
	if err != nil {
		t.Fatal(err)
	}
	if got.MID != e.MID || !bytes.Equal(got.CT, e.CT) {
		t.Fatal("round trip mismatch")
	}
	bad := [][]byte{
		[]byte(`{"v":1,"extra":true}`),
		append(b, []byte(` {}`)...),
		[]byte(`not json`),
		[]byte(`{"v":1}`),
	}
	for _, in := range bad {
		if _, err := DecodeEnvelope(in); !errors.Is(err, ErrInvalid) {
			t.Errorf("DecodeEnvelope(%.30q) = %v", in, err)
		}
	}
	if _, err := DecodeEnvelope(make([]byte, MaxEnvelopeBytes+1)); !errors.Is(err, ErrTooLarge) {
		t.Errorf("oversized envelope: %v", err)
	}
}

func TestUsernameAndPassword(t *testing.T) {
	good := map[string]string{"alice": "alice", " Bob_1 ": "bob_1", "abc": "abc", strings.Repeat("a", 32): strings.Repeat("a", 32)}
	for in, want := range good {
		got, err := ValidateUsername(in)
		if err != nil || got != want {
			t.Errorf("ValidateUsername(%q) = %q, %v", in, got, err)
		}
	}
	for _, in := range []string{"", "ab", "1abc", "_abc", "al ice", "alice!", strings.Repeat("a", 33), "élan"} {
		if _, err := ValidateUsername(in); !errors.Is(err, ErrInvalid) {
			t.Errorf("ValidateUsername(%q) accepted", in)
		}
	}
	if err := ValidatePassword("correct horse", "alice"); err != nil {
		t.Errorf("good password rejected: %v", err)
	}
	bad := []struct{ pw, user string }{
		{"short", "alice"},
		{strings.Repeat("x", 129), "alice"},
		{"aliceAlice", "alicealice"},
		{"ALICEALICE", "AliceAlice"},
	}
	for _, c := range bad {
		if err := ValidatePassword(c.pw, c.user); !errors.Is(err, ErrInvalid) {
			t.Errorf("ValidatePassword(%q,%q) accepted", c.pw, c.user)
		}
	}
}

func TestIDs(t *testing.T) {
	id, err := NewID(rand.Reader)
	if err != nil || !ValidID(id) {
		t.Fatalf("NewID = %q, %v", id, err)
	}
	if _, err := NewID(iotest.ErrReader(errors.New("no entropy"))); err == nil {
		t.Fatal("NewID ignored reader error")
	}
	for _, s := range []string{"", strings.Repeat("A", 32), strings.Repeat("g", 32), strings.Repeat("a", 31)} {
		if ValidID(s) {
			t.Errorf("ValidID(%q) = true", s)
		}
	}
}

func TestPayload(t *testing.T) {
	b, err := EncodeText("hi <there> & you")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(b, []byte("<there>")) {
		t.Fatalf("HTML escaped: %s", b)
	}
	p, text, err := DecodePayload(b)
	if err != nil || p.K != KindText || text != "hi <there> & you" {
		t.Fatalf("DecodePayload = %+v %q %v", p, text, err)
	}
	_, text, err = DecodePayload([]byte(`{"k":"image","url":"x"}`))
	if err != nil || text != UnsupportedText {
		t.Fatalf("unknown kind: %q %v", text, err)
	}
	for _, in := range []string{`nope`, `{}`, `{"k":"text","t":""}`} {
		if _, _, err := DecodePayload([]byte(in)); err == nil {
			t.Errorf("DecodePayload(%s) accepted", in)
		}
	}
	for _, s := range []string{"", strings.Repeat("x", MaxTextBytes+1), "\xff"} {
		if _, err := EncodeText(s); !errors.Is(err, ErrInvalid) {
			t.Errorf("EncodeText(%.10q) accepted", s)
		}
	}
	if _, err := EncodeText(strings.Repeat("\x01", MaxTextBytes)); !errors.Is(err, ErrInvalid) {
		t.Error("payload expanding beyond MaxPayloadBytes accepted")
	}
	if _, err := EncodeText(strings.Repeat("é", MaxTextBytes/2)); err != nil {
		t.Errorf("max-size text rejected: %v", err)
	}
}

func TestErrorCodes(t *testing.T) {
	all := []error{ErrInvalid, ErrUnauthorized, ErrForbidden, ErrNotFound, ErrConflict, ErrRateLimited, ErrTooLarge, ErrInternal}
	for _, e := range all {
		wrapped := fmt.Errorf("ctx: %w", e)
		if back := ErrFor(CodeFor(wrapped)); back != e {
			t.Errorf("%v -> %s -> %v", e, CodeFor(wrapped), back)
		}
	}
	if CodeFor(errors.New("x")) != CodeInternal || ErrFor("weird") != ErrInternal {
		t.Error("unknown errors not mapped to internal")
	}
	if err := Invalidf("bad %d", 1); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "bad 1") {
		t.Errorf("Invalidf = %v", err)
	}
}

func TestMarshalError(t *testing.T) {
	if _, err := Marshal(make(chan int)); err == nil {
		t.Fatal("Marshal(chan) succeeded")
	}
}

func FuzzDecodeEnvelope(f *testing.F) {
	b, _ := validEnvelope().Encode()
	f.Add(b)
	f.Add([]byte(`{"v":1}`))
	f.Add([]byte(`[]`))
	f.Fuzz(func(t *testing.T, data []byte) {
		e, err := DecodeEnvelope(data)
		if err != nil {
			return
		}
		if e.Validate() != nil {
			t.Fatal("decoded envelope fails validation")
		}
		again, err := e.Encode()
		if err != nil {
			t.Fatal(err)
		}
		if _, err := DecodeEnvelope(again); err != nil {
			t.Fatalf("re-encoded envelope rejected: %v", err)
		}
	})
}
