// Package mcrypto implements MSG's cryptography with the standard library
// only: identities and signed X25519 keys, fingerprints, sealed envelopes,
// padding, PBKDF2 password hashing, the client keystore and field sealing.
// The byte layouts are specified in docs/PROTOCOL.md.
//
// Every function that needs randomness takes an io.Reader; production code
// passes crypto/rand.Reader.
//
// This package may import only internal/proto.
package mcrypto
