// Package messaging is the relay's Messaging and Offline delivery feature:
// accept sealed envelopes from senders, queue them per recipient, deliver
// them through a long-polling inbox and delete them when acknowledged.
// The relay never sees keys or plaintext.
//
// Layers: handler.go (HTTP) -> service.go (rules, notifier.go) -> store.go
// (SQL). It must not import other feature packages or anything under
// internal/client.
package messaging
