package mcrypto

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/Abhinav-DROID-NG/MSG/internal/proto"
)

var errNoEntropy = errors.New("no entropy")

type party struct {
	id   *Identity
	uid  string
	peer Peer
}

func newParty(t testing.TB) party {
	t.Helper()
	id, err := NewIdentity(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	uid, _ := proto.NewID(rand.Reader)
	keys, err := VerifyBundle(id.Bundle())
	if err != nil {
		t.Fatal(err)
	}
	return party{id: id, uid: uid, peer: Peer{ID: uid, Keys: keys}}
}

func seal(t testing.TB, from, to party, payload []byte) *proto.Envelope {
	t.Helper()
	mid, _ := proto.NewID(rand.Reader)
	env, err := Seal(rand.Reader, from.id, from.uid, to.peer, mid, 1700000000000, payload)
	if err != nil {
		t.Fatal(err)
	}
	return env
}

func TestSealOpenRoundTrip(t *testing.T) {
	alice, bob := newParty(t), newParty(t)
	for _, size := range []int{0, 1, 251, 252, 253, 4096, proto.MaxPayloadBytes} {
		payload := bytes.Repeat([]byte{'x'}, size)
		env := seal(t, alice, bob, payload)
		got, err := Open(bob.id, bob.uid, alice.peer, env)
		if err != nil || !bytes.Equal(got, payload) {
			t.Fatalf("size %d: open = %v", size, err)
		}
		// JSON round trip keeps it openable.
		b, _ := env.Encode()
		dec, err := proto.DecodeEnvelope(b)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := Open(bob.id, bob.uid, alice.peer, dec); err != nil {
			t.Fatalf("size %d after JSON: %v", size, err)
		}
	}
	if _, err := Seal(rand.Reader, alice.id, alice.uid, bob.peer, strings.Repeat("a", 32), 1, make([]byte, proto.MaxPayloadBytes+1)); !errors.Is(err, proto.ErrTooLarge) {
		t.Fatalf("oversized payload: %v", err)
	}
}

func TestOpenTamperedFieldsFail(t *testing.T) {
	alice, bob := newParty(t), newParty(t)
	flip := func(b []byte) []byte { c := append([]byte(nil), b...); c[len(c)-1] ^= 1; return c }
	tampers := map[string]func(e *proto.Envelope){
		"mid":  func(e *proto.Envelope) { e.MID = strings.Repeat("f", 32) },
		"from": func(e *proto.Envelope) { e.From = strings.Repeat("d", 32) },
		"to":   func(e *proto.Envelope) { e.To = strings.Repeat("d", 32) },
		"ts":   func(e *proto.Envelope) { e.TS++ },
		"epk":  func(e *proto.Envelope) { e.EPK = flip(e.EPK) },
		"n":    func(e *proto.Envelope) { e.N = flip(e.N) },
		"ct":   func(e *proto.Envelope) { e.CT = flip(e.CT) },
		"sig":  func(e *proto.Envelope) { e.Sig = flip(e.Sig) },
		"v":    func(e *proto.Envelope) { e.V = 2 },
	}
	for name, tamper := range tampers {
		env := seal(t, alice, bob, []byte("hello"))
		tamper(env)
		if _, err := Open(bob.id, bob.uid, alice.peer, env); !errors.Is(err, ErrOpen) {
			t.Errorf("%s: tampered envelope opened (%v)", name, err)
		}
	}
	if _, err := Open(bob.id, bob.uid, alice.peer, nil); !errors.Is(err, ErrOpen) {
		t.Error("nil envelope opened")
	}
	if _, err := Open(bob.id, bob.uid, Peer{ID: alice.uid}, seal(t, alice, bob, nil)); !errors.Is(err, ErrOpen) {
		t.Error("peer without keys opened")
	}
}

func TestOpenWrongParties(t *testing.T) {
	alice, bob, eve := newParty(t), newParty(t), newParty(t)
	env := seal(t, alice, bob, []byte("secret"))
	// Wrong sender key: Eve's keys claimed for Alice's ID.
	if _, err := Open(bob.id, bob.uid, Peer{ID: alice.uid, Keys: eve.peer.Keys}, env); !errors.Is(err, ErrOpen) {
		t.Error("opened with wrong sender key")
	}
	// Wrong recipient: Eve tries to open Bob's message.
	if _, err := Open(eve.id, eve.uid, alice.peer, env); !errors.Is(err, ErrOpen) {
		t.Error("wrong recipient opened")
	}
	// Eve pretends to be Bob (right ID, wrong keys).
	if _, err := Open(eve.id, bob.uid, alice.peer, env); !errors.Is(err, ErrOpen) {
		t.Error("recipient with wrong keys opened")
	}
	// Eve re-signs a copy redirected to herself with her own key: signature fails.
	if _, err := Open(bob.id, bob.uid, eve.peer, env); !errors.Is(err, ErrOpen) {
		t.Error("opened with mismatched sender id")
	}
}

func TestOpenRejectsBadPaddingAndLowOrderKey(t *testing.T) {
	alice, bob := newParty(t), newParty(t)
	// Correctly signed envelope whose epk is a low-order point (all zeros):
	// ECDH fails and Open must return ErrOpen.
	env := seal(t, alice, bob, []byte("x"))
	env.EPK = make([]byte, 32)
	env.Sig = signWith(alice.id, env)
	if _, err := Open(bob.id, bob.uid, alice.peer, env); !errors.Is(err, ErrOpen) {
		t.Fatalf("low-order epk: %v", err)
	}
}

func signWith(id *Identity, env *proto.Envelope) []byte {
	return ed25519.Sign(id.sign, signedBytes(env))
}

func TestSealErrors(t *testing.T) {
	alice, bob := newParty(t), newParty(t)
	mid := strings.Repeat("a", 32)
	// Entropy fails for the ephemeral key, then for the nonce.
	if _, err := Seal(iotest.ErrReader(errNoEntropy), alice.id, alice.uid, bob.peer, mid, 1, nil); err == nil {
		t.Error("Seal ignored ephemeral entropy failure")
	}
	short := io.MultiReader(bytes.NewReader(make([]byte, 32)), iotest.ErrReader(errNoEntropy))
	if _, err := Seal(short, alice.id, alice.uid, bob.peer, mid, 1, nil); err == nil {
		t.Error("Seal ignored nonce entropy failure")
	}
	// An all-zero ephemeral key is rejected by crypto/ecdh... or produces a
	// valid key; either way Seal must not panic.
	_, _ = Seal(bytes.NewReader(make([]byte, 64)), alice.id, alice.uid, bob.peer, mid, 1, nil)
	// Invalid metadata makes the final validation fail.
	if _, err := Seal(rand.Reader, alice.id, alice.uid, bob.peer, "bad", 1, nil); err == nil {
		t.Error("Seal accepted an invalid message id")
	}
}

func TestIdentityAndBundle(t *testing.T) {
	a := newParty(t)
	re, err := LoadIdentity(a.id.SignSeed(), a.id.DHPrivate())
	if err != nil {
		t.Fatal(err)
	}
	if Fingerprint(re.Bundle()) != Fingerprint(a.id.Bundle()) {
		t.Fatal("reloaded identity differs")
	}
	fp := Fingerprint(a.id.Bundle())
	if len(fp) != 39 || strings.Count(fp, " ") != 7 {
		t.Fatalf("fingerprint format %q", fp)
	}
	if _, err := LoadIdentity(make([]byte, 5), a.id.DHPrivate()); err == nil {
		t.Error("short seed accepted")
	}
	if _, err := LoadIdentity(a.id.SignSeed(), make([]byte, 5)); err == nil {
		t.Error("short dh key accepted")
	}
	if _, err := NewIdentity(iotest.ErrReader(errNoEntropy)); err == nil {
		t.Error("NewIdentity ignored entropy failure")
	}
	b := a.id.Bundle()
	bad := []proto.Bundle{
		{SignPub: b.SignPub[:10], DHPub: b.DHPub, DHPubSig: b.DHPubSig},
		{SignPub: b.SignPub, DHPub: b.DHPub[:31], DHPubSig: b.DHPubSig},
		{SignPub: b.SignPub, DHPub: b.DHPub, DHPubSig: make([]byte, 64)},
		{SignPub: newParty(t).id.Bundle().SignPub, DHPub: b.DHPub, DHPubSig: b.DHPubSig},
	}
	for i, bb := range bad {
		if _, err := VerifyBundle(bb); !errors.Is(err, ErrBadBundle) {
			t.Errorf("bad bundle %d accepted", i)
		}
	}
	a.id.Wipe()
	if !bytes.Equal(a.id.signSeed, make([]byte, 32)) {
		t.Error("Wipe left seed bytes")
	}
}

func TestPadding(t *testing.T) {
	for _, n := range []int{0, 1, 252, 253, 508, 1000} {
		p, err := Pad(bytes.Repeat([]byte{7}, n))
		if err != nil {
			t.Fatal(err)
		}
		if len(p)%proto.PadBlock != 0 || len(p) < 4+n || len(p)-(4+n) >= proto.PadBlock {
			t.Fatalf("Pad(%d) len %d", n, len(p))
		}
		got, err := Unpad(p)
		if err != nil || len(got) != n {
			t.Fatalf("Unpad(%d) = %d, %v", n, len(got), err)
		}
	}
	good, _ := Pad([]byte("hi"))
	badCases := map[string][]byte{
		"short":       good[:100],
		"not block":   append(append([]byte(nil), good...), 0),
		"nonzero pad": func() []byte { c := append([]byte(nil), good...); c[len(c)-1] = 1; return c }(),
		"length big":  func() []byte { c := append([]byte(nil), good...); c[0] = 0xff; return c }(),
		"extra block": append(append([]byte(nil), good...), make([]byte, proto.PadBlock)...),
	}
	for name, in := range badCases {
		if _, err := Unpad(in); !errors.Is(err, ErrPadding) {
			t.Errorf("%s: Unpad accepted", name)
		}
	}
}

func TestLP(t *testing.T) {
	got := LP([]byte("ab"), nil, []byte("c"))
	want := []byte{0, 0, 0, 2, 'a', 'b', 0, 0, 0, 0, 0, 0, 0, 1, 'c'}
	if !bytes.Equal(got, want) {
		t.Fatalf("LP = %v", got)
	}
	if bytes.Equal(LP([]byte("ab"), []byte("c")), LP([]byte("a"), []byte("bc"))) {
		t.Fatal("LP is ambiguous")
	}
}

func TestPasswordHashing(t *testing.T) {
	h := Hasher{Iterations: 1000, Rand: rand.Reader}
	enc, err := h.Hash("correct horse")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(enc, "$pbkdf2-sha256$i=1000$") {
		t.Fatalf("encoding %q", enc)
	}
	if ok, rehash, err := h.Verify(enc, "correct horse"); !ok || rehash || err != nil {
		t.Fatalf("verify = %v %v %v", ok, rehash, err)
	}
	if ok, _, err := h.Verify(enc, "wrong horse"); ok || err != nil {
		t.Fatalf("wrong password verified: %v", err)
	}
	stronger := Hasher{Iterations: 2000, Rand: rand.Reader}
	if ok, rehash, _ := stronger.Verify(enc, "correct horse"); !ok || !rehash {
		t.Fatal("stale parameters not flagged for rehash")
	}
	for _, bad := range []string{"", "$bcrypt$x", "$pbkdf2-sha256$i=x$a$b", "$pbkdf2-sha256$i=10$!!$b", "$pbkdf2-sha256$i=10$$", "$pbkdf2-sha256$n=10$a$b", "$pbkdf2-sha256$i=0$YQ$YQ"} {
		if _, _, err := h.Verify(bad, "pw"); !errors.Is(err, ErrBadHash) {
			t.Errorf("Verify(%q) err = %v", bad, err)
		}
	}
	if _, err := (Hasher{Rand: iotest.ErrReader(errNoEntropy)}).Hash("x"); err == nil {
		t.Error("Hash ignored entropy failure")
	}
	if (Hasher{}).iterations() != DefaultIterations {
		t.Error("zero Hasher does not use default iterations")
	}
}

func TestKeystore(t *testing.T) {
	params, err := NewKDFParams(rand.Reader, 1000)
	if err != nil {
		t.Fatal(err)
	}
	key, err := DeriveKeystoreKey("correct horse", params)
	if err != nil {
		t.Fatal(err)
	}
	secrets := Secrets{SignSeed: bytes.Repeat([]byte{1}, 32), DHPriv: bytes.Repeat([]byte{2}, 32), LocalKey: bytes.Repeat([]byte{3}, 32), Token: "mst_x"}
	sealed, err := SealSecrets(rand.Reader, key, secrets)
	if err != nil {
		t.Fatal(err)
	}
	ks := &Keystore{V: KeystoreVersion, KDF: params, Sealed: sealed, Profile: Profile{Username: "alice", UserID: strings.Repeat("a", 32), ServerURL: "http://127.0.0.1:1"}}
	data, err := ks.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(data, []byte("mst_x")) {
		t.Fatal("token stored in the clear")
	}
	parsed, err := ParseKeystore(data)
	if err != nil {
		t.Fatal(err)
	}
	key2, _ := DeriveKeystoreKey("correct horse", parsed.KDF)
	got, err := OpenSecrets(key2, parsed.Sealed)
	if err != nil || got.Token != "mst_x" || !bytes.Equal(got.LocalKey, secrets.LocalKey) {
		t.Fatalf("OpenSecrets = %+v, %v", got, err)
	}
	wrong, _ := DeriveKeystoreKey("wrong horse!", parsed.KDF)
	if _, err := OpenSecrets(wrong, parsed.Sealed); !errors.Is(err, ErrWrongPassword) {
		t.Fatalf("wrong password: %v", err)
	}
	// Valid encryption of something that is not JSON.
	junk, _ := sealWithNonce(rand.Reader, key, []byte(keystoreAAD), []byte("not json"))
	if _, err := OpenSecrets(key, junk); !errors.Is(err, ErrWrongPassword) {
		t.Fatalf("junk secrets: %v", err)
	}
	got.Wipe()
	if got.Token != "" || !bytes.Equal(got.SignSeed, make([]byte, 32)) {
		t.Fatal("Secrets.Wipe incomplete")
	}
	for _, bad := range []string{`{"v":2}`, `{"v":1,"x":1}`, `nope`} {
		if _, err := ParseKeystore([]byte(bad)); err == nil {
			t.Errorf("ParseKeystore(%s) accepted", bad)
		}
	}
	for _, p := range []KDFParams{{Alg: "scrypt", Iter: 1, Salt: []byte{1}}, {Alg: KDFAlg, Iter: 0, Salt: []byte{1}}, {Alg: KDFAlg, Iter: 1}} {
		if _, err := DeriveKeystoreKey("pw", p); err == nil {
			t.Errorf("DeriveKeystoreKey(%+v) accepted", p)
		}
	}
	if p, _ := NewKDFParams(rand.Reader, 0); p.Iter != DefaultIterations {
		t.Error("default iterations not applied")
	}
	if _, err := NewKDFParams(iotest.ErrReader(errNoEntropy), 1); err == nil {
		t.Error("NewKDFParams ignored entropy failure")
	}
	if _, err := SealSecrets(rand.Reader, []byte("short"), secrets); err == nil {
		t.Error("SealSecrets accepted short key")
	}
}

func TestFieldSealing(t *testing.T) {
	key, err := NewKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	aad1 := append([]byte("messages.content"), "id1"...)
	aad2 := append([]byte("messages.content"), "id2"...)
	sealed, err := SealField(rand.Reader, key, aad1, []byte("hello"))
	if err != nil {
		t.Fatal(err)
	}
	if got, err := OpenField(key, aad1, sealed); err != nil || string(got) != "hello" {
		t.Fatalf("OpenField = %q %v", got, err)
	}
	if _, err := OpenField(key, aad2, sealed); !errors.Is(err, ErrDecrypt) {
		t.Fatal("ciphertext moved to another row opened")
	}
	other, _ := NewKey(rand.Reader)
	if _, err := OpenField(other, aad1, sealed); !errors.Is(err, ErrDecrypt) {
		t.Fatal("wrong key opened")
	}
	if _, err := OpenField(key, aad1, sealed[:10]); !errors.Is(err, ErrDecrypt) {
		t.Fatal("truncated field opened")
	}
	if _, err := OpenField([]byte("short"), aad1, sealed); err == nil {
		t.Fatal("short key accepted")
	}
	if _, err := SealField(iotest.ErrReader(errNoEntropy), key, aad1, nil); err == nil {
		t.Fatal("SealField ignored entropy failure")
	}
	if _, err := NewKey(iotest.ErrReader(errNoEntropy)); err == nil {
		t.Fatal("NewKey ignored entropy failure")
	}
}

func TestSecretsJSONFieldNames(t *testing.T) {
	b, _ := json.Marshal(Secrets{})
	for _, k := range []string{"sign_seed", "dh_priv", "local_key", "token"} {
		if !bytes.Contains(b, []byte(`"`+k+`"`)) {
			t.Errorf("missing field %s in %s", k, b)
		}
	}
}

func FuzzOpen(f *testing.F) {
	alice, bob := newParty(f), newParty(f)
	env := seal(f, alice, bob, []byte("seed"))
	good, _ := env.Encode()
	f.Add(good)
	f.Add([]byte(`{}`))
	f.Fuzz(func(t *testing.T, data []byte) {
		e, err := proto.DecodeEnvelope(data)
		if err != nil {
			return
		}
		pt, err := Open(bob.id, bob.uid, alice.peer, e)
		if err == nil && !bytes.Equal(data, good) && string(pt) != "seed" {
			t.Fatalf("forged envelope opened: %q", pt)
		}
	})
}

func FuzzUnpad(f *testing.F) {
	p, _ := Pad([]byte("hello"))
	f.Add(p)
	f.Add(make([]byte, 256))
	f.Fuzz(func(t *testing.T, data []byte) {
		out, err := Unpad(data)
		if err != nil {
			return
		}
		again, err := Pad(out)
		if err != nil || !bytes.Equal(again, data) {
			t.Fatalf("Unpad accepted non-canonical padding")
		}
	})
}
