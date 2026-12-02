package cli

import (
	"context"
	"crypto/rand"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/Abhinav-DROID-NG/MSG/internal/cli/commands"
	"github.com/Abhinav-DROID-NG/MSG/internal/client/account"
	"github.com/Abhinav-DROID-NG/MSG/internal/client/api"
	"github.com/Abhinav-DROID-NG/MSG/internal/client/contacts"
	"github.com/Abhinav-DROID-NG/MSG/internal/client/keystore"
	"github.com/Abhinav-DROID-NG/MSG/internal/client/localdb"
	"github.com/Abhinav-DROID-NG/MSG/internal/client/messaging"
	"github.com/Abhinav-DROID-NG/MSG/internal/mcrypto"
	"github.com/Abhinav-DROID-NG/MSG/internal/platform/clock"
)

// Exit codes.
const (
	ExitOK          = 0
	ExitError       = 1
	ExitUsage       = 2
	ExitAuth        = 3 // not logged in or keystore locked
	ExitUnreachable = 4
)

// defaultRetryDelay is the pause after a network error in follow modes.
const defaultRetryDelay = 5 * time.Second

// Config is what Run needs from the process.
type Config struct {
	Args    []string
	Stdin   io.Reader
	Stdout  io.Writer
	Stderr  io.Writer
	Getenv  func(string) string
	Version string
	// Optional overrides, mainly for tests.
	Clock         clock.Clock   // clock.Real{} if nil
	Rand          io.Reader     // crypto/rand.Reader if nil
	KDFIterations int           // keystore PBKDF2 iterations; 0 means the default
	RetryDelay    time.Duration // defaultRetryDelay if zero
}

// registry lists every command in the order "msg help" shows them. Add new
// commands here.
func registry() []commands.Command {
	help := &commands.Help{}
	list := []commands.Command{
		commands.Register{},
		commands.Login{},
		commands.Find{},
		commands.Add{},
		commands.ListContacts{},
		commands.Send{},
		commands.Read{},
		commands.Chat{},
		commands.History{},
		commands.Logout{},
		commands.Version{},
		help,
	}
	help.Commands = list
	return list
}

// Run parses global flags, runs one command and returns the exit code.
func Run(ctx context.Context, cfg Config) int {
	if cfg.Clock == nil {
		cfg.Clock = clock.Real{}
	}
	if cfg.Rand == nil {
		cfg.Rand = rand.Reader
	}
	if cfg.RetryDelay <= 0 {
		cfg.RetryDelay = defaultRetryDelay
	}
	cmds := registry()
	usageEnv := &commands.Env{Stdout: cfg.Stderr}
	fs := flag.NewFlagSet("msg", flag.ContinueOnError)
	fs.SetOutput(cfg.Stderr)
	fs.Usage = func() { commands.PrintUsage(usageEnv, cmds) }
	home := fs.String("home", "", "data directory")
	verbose := fs.Bool("v", false, "verbose output")
	if err := fs.Parse(cfg.Args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return ExitOK
		}
		return ExitUsage
	}
	if fs.NArg() == 0 {
		commands.PrintUsage(usageEnv, cmds)
		return ExitUsage
	}
	var cmd commands.Command
	for _, c := range cmds {
		if c.Name() == fs.Arg(0) {
			cmd = c
		}
	}
	if cmd == nil {
		fmt.Fprintf(cfg.Stderr, "msg: unknown command %q\n\n", fs.Arg(0))
		commands.PrintUsage(usageEnv, cmds)
		return ExitUsage
	}
	a := newApp(cfg, resolveHome(*home, cfg.Getenv))
	defer a.transport.CloseIdleConnections()
	if *verbose {
		fmt.Fprintf(cfg.Stderr, "msg: data directory %s\n", a.home)
	}
	err := cmd.Run(ctx, a.env, fs.Args()[1:])
	if err == nil || commands.IsHelp(err) {
		return ExitOK
	}
	if errors.Is(err, context.Canceled) && ctx.Err() != nil {
		return ExitError
	}
	fmt.Fprintln(cfg.Stderr, "msg:", explain(err, cmd.Name()))
	return ExitCode(err)
}

// resolveHome picks the data directory: --home, $MSG_HOME,
// $XDG_DATA_HOME/msg, then ~/.local/share/msg.
func resolveHome(flagHome string, getenv func(string) string) string {
	switch {
	case flagHome != "":
		return flagHome
	case getenv("MSG_HOME") != "":
		return getenv("MSG_HOME")
	case getenv("XDG_DATA_HOME") != "":
		return filepath.Join(getenv("XDG_DATA_HOME"), "msg")
	}
	h := getenv("HOME")
	if h == "" {
		h, _ = os.UserHomeDir()
	}
	return filepath.Join(h, ".local", "share", "msg")
}

// app holds the wiring for one command run.
type app struct {
	cfg       Config
	home      string
	transport *http.Transport
	acct      *account.Service
	env       *commands.Env
}

func newApp(cfg Config, home string) *app {
	a := &app{cfg: cfg, home: home, transport: api.NewTransport()}
	a.acct = account.NewService(account.Config{
		Keystore:      keystore.NewStore(home),
		Cache:         keystore.NewCache(keystore.RuntimeDir(cfg.Getenv), home, cfg.Clock),
		NewAPI:        a.newAPI,
		Clock:         cfg.Clock,
		Rand:          cfg.Rand,
		KDFIterations: cfg.KDFIterations,
	})
	a.env = &commands.Env{
		Stdin: cfg.Stdin, Stdout: cfg.Stdout, Stderr: cfg.Stderr, Home: home, Version: cfg.Version,
		Color:       isTerminal(cfg.Stdout) && cfg.Getenv("NO_COLOR") == "",
		Interactive: isTerminal(cfg.Stdin),
		Password:    a.password,
		Accounts:    accounts{a},
		Open:        a.open,
		Logout:      a.logout,
		RetryDelay:  cfg.RetryDelay,
	}
	return a
}

func (a *app) newAPI(serverURL, token string) (account.API, error) {
	return api.New(api.Options{ServerURL: serverURL, Token: token, Insecure: a.env.Insecure, Transport: a.transport})
}

// ensureHome creates the data directory with mode 0700.
func (a *app) ensureHome() error {
	if err := os.MkdirAll(a.home, 0o700); err != nil {
		return fmt.Errorf("create data directory: %w", err)
	}
	return os.Chmod(a.home, 0o700)
}

// accounts adapts the account service for commands, creating the data
// directory first.
type accounts struct{ a *app }

// Register reports an existing keystore before asking for a password.
func (x accounts) Register(ctx context.Context, server, user string, password commands.PasswordFunc) (mcrypto.Profile, error) {
	if err := x.a.ensureHome(); err != nil {
		return mcrypto.Profile{}, err
	}
	if x.a.acct.HasKeystore() {
		return x.a.acct.Register(ctx, server, user, "") // reports the existing keystore
	}
	pw, err := password()
	if err != nil {
		return mcrypto.Profile{}, err
	}
	return x.a.acct.Register(ctx, server, user, pw)
}

// Login reports a missing keystore before asking for a password.
func (x accounts) Login(ctx context.Context, server, user string, password commands.PasswordFunc) (mcrypto.Profile, error) {
	if !x.a.acct.HasKeystore() {
		return x.a.acct.Login(ctx, server, user, "") // reports the missing keystore
	}
	pw, err := password()
	if err != nil {
		return mcrypto.Profile{}, err
	}
	return x.a.acct.Login(ctx, server, user, pw)
}

func (a *app) unlockPrompt() (string, error) { return a.password("Password: ", false) }

// open unlocks the keystore and wires a logged-in session.
func (a *app) open(ctx context.Context) (*commands.Session, error) {
	sess, err := a.acct.Unlock(a.unlockPrompt)
	if err != nil {
		return nil, err
	}
	if err := account.RequireLogin(sess); err != nil {
		sess.Wipe()
		return nil, err
	}
	p := sess.Profile()
	// The stored URL was validated (including --insecure) at registration.
	client, err := api.New(api.Options{ServerURL: p.ServerURL, Token: sess.Secrets.Token, Insecure: true, Transport: a.transport})
	if err != nil {
		sess.Wipe()
		return nil, err
	}
	db, err := localdb.Open(ctx, filepath.Join(a.home, localdb.FileName), p.UserID, sess.Secrets.LocalKey, a.cfg.Rand)
	if err != nil {
		sess.Wipe()
		return nil, err
	}
	id, err := mcrypto.LoadIdentity(sess.Secrets.SignSeed, sess.Secrets.DHPriv)
	if err != nil {
		_ = db.Close()
		sess.Wipe()
		return nil, err
	}
	c := contacts.NewService(client, db, a.cfg.Clock, p.UserID)
	m := messaging.NewService(messaging.Config{API: client, Peers: c, Store: db, Self: id, SelfID: p.UserID,
		Clock: a.cfg.Clock, Rand: a.cfg.Rand})
	return &commands.Session{Profile: p, Contacts: c, Messaging: m, Close: func() {
		_ = db.Close()
		id.Wipe()
		sess.Wipe()
	}}, nil
}

func (a *app) logout(ctx context.Context) error {
	sess, err := a.acct.Unlock(a.unlockPrompt)
	if err != nil {
		return err
	}
	defer sess.Wipe()
	return a.acct.Logout(ctx, sess)
}
