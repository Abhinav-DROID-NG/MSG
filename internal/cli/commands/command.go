package commands

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"time"

	"github.com/Abhinav-DROID-NG/MSG/internal/client/localdb"
	"github.com/Abhinav-DROID-NG/MSG/internal/client/messaging"
	"github.com/Abhinav-DROID-NG/MSG/internal/mcrypto"
)

// Command is one msg subcommand.
type Command interface {
	Name() string
	Summary() string
	Run(ctx context.Context, env *Env, args []string) error
}

// ErrUsage marks a command-line usage error (exit code 2).
var ErrUsage = errors.New("usage error")

// errHelp is returned after a command printed its own --help.
var errHelp = errors.New("help requested")

// IsHelp reports whether err means the user asked for --help.
func IsHelp(err error) bool { return errors.Is(err, errHelp) || errors.Is(err, flag.ErrHelp) }

// Usagef returns an ErrUsage with a message.
func Usagef(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrUsage, fmt.Sprintf(format, args...))
}

// PasswordFunc asks for a password when (and only when) it is needed.
type PasswordFunc func() (string, error)

// Accounts is what the account commands need. The password is requested
// lazily so that, for example, a missing keystore is reported first.
type Accounts interface {
	Register(ctx context.Context, serverURL, username string, password PasswordFunc) (mcrypto.Profile, error)
	Login(ctx context.Context, serverURL, username string, password PasswordFunc) (mcrypto.Profile, error)
}

// Contacts is what the contacts commands need.
type Contacts interface {
	Find(ctx context.Context, username string) (localdb.Peer, error)
	Add(ctx context.Context, username string) (localdb.Peer, error)
	List(ctx context.Context) ([]localdb.Peer, error)
	Contact(ctx context.Context, username string) (localdb.Peer, error)
}

// Messaging is what the messaging commands need.
type Messaging interface {
	Send(ctx context.Context, username, text string) (messaging.Message, error)
	Receive(ctx context.Context, wait time.Duration) ([]messaging.Message, []string, error)
	History(ctx context.Context, username string, n int) ([]messaging.Message, error)
}

// Session is an unlocked, logged-in client.
type Session struct {
	Profile   mcrypto.Profile
	Contacts  Contacts
	Messaging Messaging
	Close     func()
}

// Env is everything a command may use. internal/cli/app.go fills it in.
type Env struct {
	Stdin       io.Reader
	Stdout      io.Writer
	Stderr      io.Writer
	Home        string // data directory
	Version     string
	Color       bool // stdout is a terminal and NO_COLOR is unset
	Interactive bool // stdin is a terminal
	// Insecure allows http:// to non-loopback servers (set by --insecure).
	Insecure bool
	// Password asks for a password (or reads MSG_PASSWORD_FILE). With
	// confirm it asks twice on a terminal.
	Password func(prompt string, confirm bool) (string, error)
	Accounts Accounts
	// Open unlocks the keystore (prompting if needed) and returns a
	// logged-in session. The caller must call Session.Close.
	Open func(ctx context.Context) (*Session, error)
	// Logout ends the session on the server and locally.
	Logout func(ctx context.Context) error
	// RetryDelay is how long follow modes wait after a network error.
	RetryDelay time.Duration
}

// flags returns a FlagSet for a command whose usage line is usage.
func flags(env *Env, name, usage, summary string) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(env.Stderr)
	fs.Usage = func() {
		fmt.Fprintf(env.Stderr, "Usage: msg %s\n\n%s\n", usage, summary)
		var hasFlags bool
		fs.VisitAll(func(*flag.Flag) { hasFlags = true })
		if hasFlags {
			fmt.Fprintln(env.Stderr, "\nFlags:")
			fs.PrintDefaults()
		}
	}
	return fs
}

// parse parses args, allowing flags before and after positional
// arguments ("--" ends flag parsing), and checks the number of positional
// arguments. maxArgs < 0 means no upper limit.
func parse(fs *flag.FlagSet, args []string, minArgs, maxArgs int) ([]string, error) {
	var pos []string
	for {
		if err := fs.Parse(args); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return nil, errHelp
			}
			return nil, fmt.Errorf("%w: %v", ErrUsage, err)
		}
		rest := fs.Args()
		if len(rest) == 0 {
			break
		}
		if consumed := len(args) - len(rest); consumed > 0 && args[consumed-1] == "--" {
			pos = append(pos, rest...)
			break
		}
		pos = append(pos, rest[0])
		args = rest[1:]
	}
	if n := len(pos); n < minArgs || (maxArgs >= 0 && n > maxArgs) {
		fs.Usage()
		return nil, Usagef("wrong number of arguments")
	}
	return pos, nil
}
