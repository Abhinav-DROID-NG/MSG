package mcrypto

import "io"

// SealField encrypts a database field under key with AES-256-GCM. aad binds
// the ciphertext to its location (for example "messages.content" || id) so
// it cannot be moved to another row. The result is nonce || ciphertext.
func SealField(r io.Reader, key, aad, plaintext []byte) ([]byte, error) {
	return sealWithNonce(r, key, aad, plaintext)
}

// OpenField reverses SealField. It returns ErrDecrypt if the key, aad or
// data do not match.
func OpenField(key, aad, sealed []byte) ([]byte, error) {
	return openWithNonce(key, aad, sealed)
}
