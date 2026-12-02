// Package keystore stores the client's keystore.json (mode 0600) and the
// unlock cache: the derived keystore key, kept for 8 hours in a 0600 file
// inside a 0700 runtime directory so that commands do not ask for the
// password every time. The cryptography lives in internal/mcrypto.
//
// It must not import anything under internal/server or any client feature
// package.
package keystore
