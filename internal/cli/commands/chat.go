package commands

import (
	"bufio"
	"context"
	"errors"
	"strings"
	"sync"

	"github.com/Abhinav-DROID-NG/MSG/internal/proto"
)

// chatHistory is how many past messages chat shows on open.
const chatHistory = 20

// Chat is "msg chat".
type Chat struct{}

// Name implements Command.
func (Chat) Name() string { return "chat" }

// Summary implements Command.
func (Chat) Summary() string { return "Open an interactive conversation" }

// Run implements Command.
func (c Chat) Run(ctx context.Context, env *Env, args []string) error {
	fs := flags(env, c.Name(), "chat <username>", c.Summary()+
		".\nShows the last 20 messages, then sends each line you type.\nType /quit or press Ctrl-D to leave.")
	pos, err := parse(fs, args, 1, 1)
	if err != nil {
		return err
	}
	sess, err := env.Open(ctx)
	if err != nil {
		return err
	}
	defer sess.Close()
	peer, err := sess.Contacts.Contact(ctx, pos[0])
	if err != nil {
		return err
	}
	ch := &chatSession{env: env, sess: sess, peer: peer.Username, out: &syncWriter{w: env.Stdout}}
	return ch.run(ctx)
}

type chatSession struct {
	env  *Env
	sess *Session
	peer string
	out  *syncWriter
}

func (c *chatSession) prompt() string {
	if c.env.Interactive {
		return "> "
	}
	return ""
}

// cr returns a carriage return on a terminal so incoming messages start at
// the beginning of the prompt line.
func (c *chatSession) cr() string {
	if c.env.Interactive {
		return "\r"
	}
	return ""
}

func (c *chatSession) run(ctx context.Context) error {
	hist, err := c.sess.Messaging.History(ctx, c.peer, chatHistory)
	if err != nil && !errors.Is(err, proto.ErrNotFound) {
		return err
	}
	c.out.printf("Chatting with %s. Type /quit or press Ctrl-D to leave.\n", c.peer)
	for _, m := range hist {
		c.out.printf("%s\n", FormatMessage(m, c.sess.Profile.Username, c.env.Color))
	}

	pollCtx, stopPoll := context.WithCancel(ctx)
	var wg sync.WaitGroup
	wg.Add(1)
	go func() { defer wg.Done(); c.poll(pollCtx) }()
	defer func() { stopPoll(); wg.Wait() }()

	lines := make(chan string)
	go c.readLines(pollCtx, lines)
	for {
		c.out.printf("%s", c.prompt())
		select {
		case <-ctx.Done():
			c.out.printf("\n")
			return nil
		case line, ok := <-lines:
			if !ok {
				c.out.printf("\n")
				return nil
			}
			line = strings.TrimSpace(line)
			if line == "/quit" {
				return nil
			}
			if line == "" {
				continue
			}
			if _, err := c.sess.Messaging.Send(ctx, c.peer, line); err != nil {
				if errors.Is(err, proto.ErrUnauthorized) {
					return err
				}
				c.out.printf("error: %v\n", err)
			}
		}
	}
}

// readLines sends each stdin line to lines and closes it at EOF. It stops
// early when ctx is done; a read already blocked on a terminal ends when the
// process exits.
func (c *chatSession) readLines(ctx context.Context, lines chan<- string) {
	defer close(lines)
	sc := bufio.NewScanner(c.env.Stdin)
	sc.Buffer(make([]byte, 0, 4096), 4*proto.MaxTextBytes)
	for sc.Scan() {
		select {
		case lines <- sc.Text():
		case <-ctx.Done():
			return
		}
	}
}

// poll long-polls the inbox and prints incoming messages until ctx is done.
func (c *chatSession) poll(ctx context.Context) {
	for ctx.Err() == nil {
		msgs, warns, err := c.sess.Messaging.Receive(ctx, pollWait)
		for _, w := range warns {
			c.out.printf("%swarning: %s\n%s", c.cr(), Sanitize(w), c.prompt())
		}
		for _, m := range msgs {
			if m.Peer == c.peer {
				c.out.printf("%s%s\n%s", c.cr(), FormatMessage(m, c.sess.Profile.Username, c.env.Color), c.prompt())
			} else {
				c.out.printf("%snew message from %s\n%s", c.cr(), m.Peer, c.prompt())
			}
		}
		if err != nil && ctx.Err() == nil {
			c.out.printf("%swarning: %v; retrying in %s\n%s", c.cr(), err, c.env.RetryDelay, c.prompt())
			sleep(ctx, c.env.RetryDelay)
		}
	}
}
