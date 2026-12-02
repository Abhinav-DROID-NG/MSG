package commands

import (
	"context"
	"fmt"
)

// History is "msg history".
type History struct{}

// Name implements Command.
func (History) Name() string { return "history" }

// Summary implements Command.
func (History) Summary() string { return "Show past messages" }

// Run implements Command.
func (c History) Run(ctx context.Context, env *Env, args []string) error {
	fs := flags(env, c.Name(), "history <username> [-n 50]", c.Summary()+" with a user, oldest first.")
	n := fs.Int("n", 50, "number of messages to show")
	pos, err := parse(fs, args, 1, 1)
	if err != nil {
		return err
	}
	if *n < 1 {
		return Usagef("-n must be at least 1")
	}
	sess, err := env.Open(ctx)
	if err != nil {
		return err
	}
	defer sess.Close()
	msgs, err := sess.Messaging.History(ctx, pos[0], *n)
	if err != nil {
		return err
	}
	if len(msgs) == 0 {
		fmt.Fprintf(env.Stdout, "No messages with %s yet.\n", pos[0])
	}
	for _, m := range msgs {
		fmt.Fprintln(env.Stdout, FormatMessage(m, sess.Profile.Username, env.Color))
	}
	return nil
}
