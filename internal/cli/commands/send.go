package commands

import (
	"context"
	"fmt"
	"io"
	"strings"

	"github.com/Abhinav-DROID-NG/MSG/internal/proto"
)

// Send is "msg send".
type Send struct{}

// Name implements Command.
func (Send) Name() string { return "send" }

// Summary implements Command.
func (Send) Summary() string { return "Send one message" }

// Run implements Command.
func (c Send) Run(ctx context.Context, env *Env, args []string) error {
	fs := flags(env, c.Name(), "send <username> <text...>", c.Summary()+
		". Use - as the text to read it from standard input.")
	pos, err := parse(fs, args, 2, -1)
	if err != nil {
		return err
	}
	text := strings.Join(pos[1:], " ")
	if text == "-" {
		b, err := io.ReadAll(io.LimitReader(env.Stdin, proto.MaxTextBytes+2))
		if err != nil {
			return fmt.Errorf("read message from stdin: %w", err)
		}
		text = strings.TrimSuffix(strings.TrimSuffix(string(b), "\n"), "\r")
	}
	sess, err := env.Open(ctx)
	if err != nil {
		return err
	}
	defer sess.Close()
	m, err := sess.Messaging.Send(ctx, pos[0], text)
	if err != nil {
		return err
	}
	fmt.Fprintf(env.Stdout, "Sent to %s.\n", m.Peer)
	return nil
}
