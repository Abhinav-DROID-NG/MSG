// Package contacts is the relay's Contacts feature: look up a user by
// username, add a contact and list contacts.
//
// Layers: handler.go (HTTP) -> service.go (rules) -> store.go (SQL).
// It must not import other feature packages or anything under
// internal/client.
package contacts
