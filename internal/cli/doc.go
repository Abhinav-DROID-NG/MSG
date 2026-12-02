// Package cli is the msg command-line client: global flags, the command
// registry, exit codes and the wiring of client features into the Env that
// commands receive. app.go is the only client file that may import several
// feature packages.
//
// It must not import anything under internal/server.
package cli
