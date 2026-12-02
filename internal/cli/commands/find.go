package commands

import (
	"context"
	"fmt"

	"github.com/Abhinav-DROID-NG/MSG/internal/mcrypto"
)

// Find is "msg find".
type Find struct{}

// Name implements Command.
func (Find) Name() string { return "find" }

// Summary implements Command.
func (Find) Summary() string { return "Show a user and their key fingerprint" }

// Run implements Command.
func (c Find) Run(ctx context.Context, env *Env, args []string) error {
	fs := flags(env, c.Name(), "find <username>", c.Summary()+".\nCompare the fingerprint with the user over another channel.")
	pos, err := parse(fs, args, 1, 1)
	if err != nil {
		return err
	}
	sess, err := env.Open(ctx)
	if err != nil {
		return err
	}
	defer sess.Close()
	p, err := sess.Contacts.Find(ctx, pos[0])
	if err != nil {
		return err
	}
	status := "not a contact (add with: msg add " + p.Username + ")"
	if p.IsContact {
		status = "contact"
	}
	fmt.Fprintf(env.Stdout, "%s\n  user id:     %s\n  fingerprint: %s\n  status:      %s\n",
		p.Username, p.UserID, mcrypto.Fingerprint(p.Bundle), status)
	return nil
}
