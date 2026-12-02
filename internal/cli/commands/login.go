package commands

import (
	"context"
	"fmt"
)

// Login is "msg login".
type Login struct{}

// Name implements Command.
func (Login) Name() string { return "login" }

// Summary implements Command.
func (Login) Summary() string { return "Log in with an existing keystore" }

// Run implements Command.
func (c Login) Run(ctx context.Context, env *Env, args []string) error {
	fs := flags(env, c.Name(), "login [--server URL] [--insecure] <username>", c.Summary())
	server := fs.String("server", "", "relay URL (default: the one in the keystore)")
	insecure := fs.Bool("insecure", false, "allow plain http to a server that is not on this machine")
	pos, err := parse(fs, args, 1, 1)
	if err != nil {
		return err
	}
	env.Insecure = *insecure
	p, err := env.Accounts.Login(ctx, *server, pos[0], func() (string, error) {
		return env.Password("Password: ", false)
	})
	if err != nil {
		return err
	}
	fmt.Fprintf(env.Stdout, "Logged in as %s on %s.\n", p.Username, p.ServerURL)
	return nil
}
