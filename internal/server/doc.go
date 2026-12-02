// Package server wires the relay together: configuration, the HTTP server,
// every feature's routes (account, contacts, messaging), the janitor and
// graceful shutdown. app.go is the only file in the relay that may import
// several feature packages.
//
// It must not import anything under internal/client.
package server
