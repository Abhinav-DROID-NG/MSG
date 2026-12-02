// Package account is the relay's Accounts and Logout feature: registration,
// login with lockout, session tokens, authentication and logout.
//
// Layers: handler.go (HTTP) -> service.go (rules) -> store.go (SQL).
// It must not import other feature packages or anything under
// internal/client.
package account
