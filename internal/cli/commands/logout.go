package commands

import (
	"context"
	"fmt"
)

// Logout is "msg logout".
type Logout struct{}

// Name implements Command.
func (Logout) Name() string { return "logout" }

// Summary implements Command.
func (Logout) Summary() string { return "End the session" }

// Run implements Command.
func (c Logout) Run(ctx context.Context, env *Env, args []string) error {
	fs := flags(env, c.Name(), "logout", c.Summary()+". The keystore and history stay on disk.")
	if _, err := parse(fs, args, 0, 0); err != nil {
		return err
	}
	if err := env.Logout(ctx); err != nil {
		return err
	}
	fmt.Fprintln(env.Stdout, "Logged out.")
	return nil
}
