package commands

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/Abhinav-DROID-NG/MSG/internal/proto"
)

// pollWait is how long follow modes long-poll per request.
const pollWait = 25 * time.Second

// Read is "msg read".
type Read struct{}

// Name implements Command.
func (Read) Name() string { return "read" }

// Summary implements Command.
func (Read) Summary() string { return "Fetch and print new messages" }

// Run implements Command.
func (c Read) Run(ctx context.Context, env *Env, args []string) error {
	fs := flags(env, c.Name(), "read [--follow]", c.Summary()+".")
	follow := fs.Bool("follow", false, "keep waiting for new messages until interrupted")
	if _, err := parse(fs, args, 0, 0); err != nil {
		return err
	}
	sess, err := env.Open(ctx)
	if err != nil {
		return err
	}
	defer sess.Close()
	if !*follow {
		msgs, warns, err := sess.Messaging.Receive(ctx, 0)
		printWarnings(env, warns)
		for _, m := range msgs {
			fmt.Fprintln(env.Stdout, FormatMessage(m, sess.Profile.Username, env.Color))
		}
		if err == nil && len(msgs) == 0 {
			fmt.Fprintln(env.Stdout, "No new messages.")
		}
		return err
	}
	for ctx.Err() == nil {
		msgs, warns, err := sess.Messaging.Receive(ctx, pollWait)
		printWarnings(env, warns)
		for _, m := range msgs {
			fmt.Fprintln(env.Stdout, FormatMessage(m, sess.Profile.Username, env.Color))
		}
		if err != nil && ctx.Err() == nil {
			if !errors.Is(err, proto.ErrUnreachable) {
				return err
			}
			fmt.Fprintf(env.Stderr, "warning: %v; retrying in %s\n", err, env.RetryDelay)
			sleep(ctx, env.RetryDelay)
		}
	}
	return nil
}

func printWarnings(env *Env, warns []string) {
	for _, w := range warns {
		fmt.Fprintln(env.Stderr, "warning:", Sanitize(w))
	}
}

// sleep waits for d or until ctx is done.
func sleep(ctx context.Context, d time.Duration) {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
	case <-t.C:
	}
}
