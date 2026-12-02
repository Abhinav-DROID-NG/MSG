package commands

import (
	"context"
	"fmt"

	"github.com/Abhinav-DROID-NG/MSG/internal/mcrypto"
)

// Add is "msg add".
type Add struct{}

// Name implements Command.
func (Add) Name() string { return "add" }

// Summary implements Command.
func (Add) Summary() string { return "Add a contact" }

// Run implements Command.
func (c Add) Run(ctx context.Context, env *Env, args []string) error {
	fs := flags(env, c.Name(), "add <username>", c.Summary())
	pos, err := parse(fs, args, 1, 1)
	if err != nil {
		return err
	}
	sess, err := env.Open(ctx)
	if err != nil {
		return err
	}
	defer sess.Close()
	p, err := sess.Contacts.Add(ctx, pos[0])
	if err != nil {
		return err
	}
	fmt.Fprintf(env.Stdout, "Added %s (fingerprint %s).\n", p.Username, mcrypto.Fingerprint(p.Bundle))
	return nil
}
