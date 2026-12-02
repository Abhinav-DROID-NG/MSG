// Package contacts is the client's Contacts feature: find a user, add a
// contact, list contacts, and pin every user's public key bundle on first
// sight (trust on first use). A later mismatch is refused with an error
// that names both fingerprints.
//
// It must not import other client feature packages or anything under
// internal/server.
package contacts
