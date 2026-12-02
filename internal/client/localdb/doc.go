// Package localdb is the client's local SQLite database: pinned peers and
// the message history. Message contents are sealed with mcrypto.SealField
// under the keystore's local key; metadata is not encrypted.
//
// It must not import anything under internal/server or any client feature
// package.
package localdb
