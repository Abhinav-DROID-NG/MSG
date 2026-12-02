package commands

import (
	"context"
	"fmt"

	"github.com/Abhinav-DROID-NG/MSG/internal/mcrypto"
)

// ListContacts is "msg contacts".
type ListContacts struct{}

// Name implements Command.
func (ListContacts) Name() string { return "contacts" }

// Summary implements Command.
func (ListContacts) Summary() string { return "List contacts" }

// Run implements Command.
func (c ListContacts) Run(ctx context.Context, env *Env, args []string) error {
	fs := flags(env, c.Name(), "contacts", c.Summary())
	if _, err := parse(fs, args, 0, 0); err != nil {
		return err
	}
	sess, err := env.Open(ctx)
	if err != nil {
		return err
	}
	defer sess.Close()
	list, err := sess.Contacts.List(ctx)
	if err != nil {
		return err
	}
	if len(list) == 0 {
		fmt.Fprintln(env.Stdout, "No contacts yet. Add one with: msg add <username>")
		return nil
	}
	for _, p := range list {
		fmt.Fprintf(env.Stdout, "%-32s %s\n", p.Username, mcrypto.Fingerprint(p.Bundle))
	}
	return nil
}
