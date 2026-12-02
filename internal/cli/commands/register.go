package commands

import (
	"context"
	"fmt"
)

// DefaultServer is the relay used by register when --server is not given.
const DefaultServer = "http://127.0.0.1:8080"

// Register is "msg register".
type Register struct{}

// Name implements Command.
func (Register) Name() string { return "register" }

// Summary implements Command.
func (Register) Summary() string { return "Create an account and log in" }

// Run implements Command.
func (c Register) Run(ctx context.Context, env *Env, args []string) error {
	fs := flags(env, c.Name(), "register [--server URL] [--insecure] <username>", c.Summary())
	server := fs.String("server", DefaultServer, "relay URL")
	insecure := fs.Bool("insecure", false, "allow plain http to a server that is not on this machine")
	pos, err := parse(fs, args, 1, 1)
	if err != nil {
		return err
	}
	env.Insecure = *insecure
	p, err := env.Accounts.Register(ctx, *server, pos[0], func() (string, error) {
		return env.Password("Choose a password (10-128 characters): ", true)
	})
	if err != nil {
		return err
	}
	fmt.Fprintf(env.Stdout, "Registered %s on %s and logged in.\n", p.Username, p.ServerURL)
	return nil
}
