// Package messaging is the client's Messaging, Offline delivery and
// Message history feature: seal and send text messages, fetch, verify,
// decrypt, store and acknowledge incoming envelopes, and read the local
// history.
//
// It must not import other client feature packages or anything under
// internal/server. Contact lookups go through the Peers interface, which
// the wiring in internal/cli/app.go satisfies with the contacts feature.
package messaging
