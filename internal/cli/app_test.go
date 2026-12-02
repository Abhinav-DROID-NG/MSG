package cli

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Abhinav-DROID-NG/MSG/internal/cli/commands"
	"github.com/Abhinav-DROID-NG/MSG/internal/client/account"
	"github.com/Abhinav-DROID-NG/MSG/internal/client/keystore"
	"github.com/Abhinav-DROID-NG/MSG/internal/platform/clock"
	"github.com/Abhinav-DROID-NG/MSG/internal/platform/logging"
	"github.com/Abhinav-DROID-NG/MSG/internal/proto"
	"github.com/Abhinav-DROID-NG/MSG/internal/server"
)

type world struct {
	t       *testing.T
	url     string
	dir     string
	env     map[string]string
	stopSrv func()
}

func newWorld(t *testing.T) *world {
	t.Helper()
	dir := t.TempDir()
	db, _, err := server.OpenDB(context.Background(), filepath.Join(dir, "msgd.db"))
	if err != nil {
		t.Fatal(err)
	}
	app, err := server.New(server.DefaultConfig(), server.Deps{DB: db, Clock: clock.Real{}, Rand: rand.Reader,
		Logger: logging.Discard(), PasswordIterations: 1000})
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { _ = app.Serve(ctx, ln); close(done) }()
	pw := filepath.Join(dir, "pw")
	if err := os.WriteFile(pw, []byte("correct horse battery\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	w := &world{t: t, url: "http://" + ln.Addr().String(), dir: dir,
		env: map[string]string{"MSG_PASSWORD_FILE": pw, "XDG_RUNTIME_DIR": filepath.Join(dir, "run"), "NO_COLOR": "1"}}
	var once sync.Once
	w.stopSrv = func() { once.Do(func() { cancel(); <-done; _ = db.Close() }) }
	t.Cleanup(w.stopSrv)
	return w
}

type result struct {
	code           int
	stdout, stderr string
}

// run executes msg with --home set to the user's directory.
func (w *world) run(user string, stdin io.Reader, args ...string) result {
	return w.runCtx(context.Background(), user, stdin, args...)
}

func (w *world) runCtx(ctx context.Context, user string, stdin io.Reader, args ...string) result {
	var out, errb bytes.Buffer
	if stdin == nil {
		stdin = strings.NewReader("")
	}
	code := Run(ctx, Config{
		Args:  append([]string{"--home", filepath.Join(w.dir, user)}, args...),
		Stdin: stdin, Stdout: &out, Stderr: &errb,
		Getenv: func(k string) string { return w.env[k] }, Version: "test",
		KDFIterations: 1000, RetryDelay: 10 * time.Millisecond,
	})
	return result{code, out.String(), errb.String()}
}

func (w *world) must(user string, stdin io.Reader, want string, args ...string) result {
	w.t.Helper()
	r := w.run(user, stdin, args...)
	if r.code != 0 || !strings.Contains(r.stdout, want) {
		w.t.Fatalf("msg %v: code %d\nstdout: %s\nstderr: %s", args, r.code, r.stdout, r.stderr)
	}
	return r
}

func (w *world) expect(user string, code int, wantErr string, args ...string) {
	w.t.Helper()
	r := w.run(user, nil, args...)
	if r.code != code || !strings.Contains(r.stderr, wantErr) {
		w.t.Fatalf("msg %v: code %d (want %d)\nstdout: %s\nstderr: %s", args, r.code, code, r.stdout, r.stderr)
	}
}

func TestEveryCommand(t *testing.T) {
	w := newWorld(t)
	w.must("alice", nil, "Registered alice", "register", "--server", w.url, "alice")
	w.must("bob", nil, "Registered bob", "register", "--server", w.url, "bob")
	w.expect("alice", 1, "already exists", "register", "--server", w.url, "alice")
	w.expect("carol", 1, "taken", "register", "--server", w.url, "Bob")
	if _, err := os.Stat(filepath.Join(w.dir, "carol", keystore.FileName)); !os.IsNotExist(err) {
		t.Fatal("failed registration left a keystore")
	}

	r := w.must("alice", nil, "fingerprint:", "find", "bob")
	if !strings.Contains(r.stdout, "not a contact") {
		t.Fatalf("find: %s", r.stdout)
	}
	w.expect("alice", 1, "not found", "find", "zed")
	w.expect("alice", 1, "not in your contacts", "send", "bob", "too early")
	w.must("alice", nil, "No contacts yet", "contacts")
	w.must("alice", nil, "Added bob", "add", "bob")
	w.must("alice", nil, "bob ", "contacts")

	// Alice sends while Bob is offline; text from args and from stdin.
	w.must("alice", nil, "Sent to bob.", "send", "bob", "hello", "bob")
	w.must("alice", strings.NewReader("evil \x1b[31mred\x1b[0m\nsecond line\n"), "Sent to bob.", "send", "bob", "-")
	w.expect("alice", 1, "longer than", "send", "bob", strings.Repeat("x", proto.MaxTextBytes+1))

	r = w.must("bob", nil, "alice: hello bob", "read")
	if strings.Contains(r.stdout, "\x1b") || !strings.Contains(r.stdout, "\n    second line") {
		t.Fatalf("read output not sanitized: %q", r.stdout)
	}
	w.must("bob", nil, "No new messages.", "read")
	w.must("bob", nil, "alice: hello bob", "history", "alice")
	r = w.must("bob", nil, "second line", "history", "-n", "1", "alice")
	if strings.Contains(r.stdout, "hello bob") {
		t.Fatalf("history -n 1 showed too much: %s", r.stdout)
	}
	w.must("bob", nil, "second line", "history", "alice", "-n", "1") // flags after arguments
	w.expect("bob", 1, "no conversation with carol", "history", "carol")
	w.expect("bob", 2, "", "history", "alice", "-n", "0")

	// Chat: Bob adds Alice, replies through chat, sees history.
	w.must("bob", nil, "Added alice", "add", "alice")
	r = w.must("bob", strings.NewReader("hi from chat\n\n/quit\n"), "Chatting with alice", "chat", "alice")
	if !strings.Contains(r.stdout, "alice: hello bob") {
		t.Fatalf("chat did not show history: %s", r.stdout)
	}
	w.expect("bob", 1, "not in your contacts", "chat", "carol")
	w.must("alice", nil, "bob: hi from chat", "read")

	// Logout keeps the keystore and history; login restores access.
	w.must("alice", nil, "Logged out.", "logout")
	w.expect("alice", ExitAuth, "not logged in", "contacts")
	w.must("alice", nil, "Logged out.", "logout") // already logged out: still fine
	w.expect("alice", 1, "belongs to server", "login", "alice", "--server", "http://127.0.0.1:1")
	w.expect("alice", 1, "belongs to \"alice\"", "login", "bob")
	w.must("alice", nil, "Logged in as alice", "login", "alice")
	w.must("alice", nil, "bob: hi from chat", "history", "bob")

	// Server-side revocation is reported with exit code 3.
	w.must("bob", nil, "Logged out.", "logout")
	w.must("bob", nil, "Logged in", "login", "bob")

	w.stopSrv()
	w.expect("alice", ExitUnreachable, "cannot reach the server", "contacts")
	w.expect("alice", ExitUnreachable, "cannot reach the server", "send", "bob", "offline")
	w.expect("alice", ExitUnreachable, "", "read")
}

func TestLoginWithoutKeystoreAndLocked(t *testing.T) {
	w := newWorld(t)
	w.expect("dave", ExitAuth, "single-device", "login", "dave")
	w.expect("dave", ExitAuth, "msg register", "contacts")
	w.must("dave", nil, "Registered", "register", "--server", w.url, "dave")
	// Without a cached key or a password source, commands report "locked".
	if err := os.RemoveAll(w.env["XDG_RUNTIME_DIR"]); err != nil {
		t.Fatal(err)
	}
	delete(w.env, "MSG_PASSWORD_FILE")
	w.expect("dave", ExitAuth, "not a terminal", "contacts")
	w.expect("dave", ExitAuth, "not a terminal", "logout")
	w.expect("erin", ExitAuth, "not a terminal", "register", "--server", w.url, "erin")
	w.env["MSG_PASSWORD_FILE"] = filepath.Join(w.dir, "missing")
	w.expect("dave", ExitError, "MSG_PASSWORD_FILE", "contacts")
	bad := filepath.Join(w.dir, "badpw")
	_ = os.WriteFile(bad, []byte("not the password\r\n"), 0o600)
	w.env["MSG_PASSWORD_FILE"] = bad
	w.expect("dave", ExitAuth, "wrong password", "contacts")
}

func TestReadFollowAndChatLive(t *testing.T) {
	w := newWorld(t)
	for _, u := range []string{"alice", "bob"} {
		w.must(u, nil, "Registered", "register", "--server", w.url, u)
	}
	w.must("alice", nil, "Added", "add", "bob")
	w.must("bob", nil, "Added", "add", "alice")

	// read --follow prints messages as they arrive until cancelled.
	ctx, cancel := context.WithCancel(context.Background())
	var follow result
	done := make(chan struct{})
	go func() { follow = w.runCtx(ctx, "bob", nil, "read", "--follow"); close(done) }()
	time.Sleep(300 * time.Millisecond)
	w.must("alice", nil, "Sent", "send", "bob", "live one")
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		r := w.run("bob", nil, "history", "alice")
		if strings.Contains(r.stdout, "live one") {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	cancel()
	<-done
	if follow.code != 0 || !strings.Contains(follow.stdout, "alice: live one") {
		t.Fatalf("follow: %+v", follow)
	}

	// Chat shows incoming messages from the peer and notices from others.
	w.must("carol", nil, "Registered", "register", "--server", w.url, "carol")
	w.must("carol", nil, "Added", "add", "bob")
	pr, pw := io.Pipe()
	var chat result
	chatDone := make(chan struct{})
	go func() { chat = w.run("bob", pr, "chat", "alice"); close(chatDone) }()
	time.Sleep(300 * time.Millisecond)
	w.must("alice", nil, "Sent", "send", "bob", "during chat")
	w.must("carol", nil, "Sent", "send", "bob", "psst")
	deadline = time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		r := w.run("bob", nil, "history", "carol")
		if strings.Contains(r.stdout, "psst") {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	time.Sleep(100 * time.Millisecond)
	_ = pw.Close() // Ctrl-D
	<-chatDone
	if chat.code != 0 || !strings.Contains(chat.stdout, "alice: during chat") || !strings.Contains(chat.stdout, "new message from carol") {
		t.Fatalf("chat: %+v", chat)
	}

	// Chat ends cleanly when its context is cancelled (Ctrl-C).
	ctx, cancel = context.WithCancel(context.Background())
	pr2, pw2 := io.Pipe()
	defer pw2.Close()
	chatDone = make(chan struct{})
	go func() { chat = w.runCtx(ctx, "bob", pr2, "chat", "alice"); close(chatDone) }()
	time.Sleep(200 * time.Millisecond)
	cancel()
	<-chatDone
	if chat.code != 0 {
		t.Fatalf("chat after cancel: %+v", chat)
	}
}

func TestUsageHelpAndVersion(t *testing.T) {
	w := newWorld(t)
	r := w.run("x", nil)
	if r.code != ExitUsage || !strings.Contains(r.stderr, "Commands:") {
		t.Fatalf("no args: %+v", r)
	}
	r = w.must("x", nil, "Commands:", "help")
	for _, name := range []string{"register", "login", "find", "add", "contacts", "send", "read", "chat", "history", "logout", "version", "help"} {
		if !strings.Contains(r.stdout, "\n  "+name+" ") {
			t.Errorf("help does not list %s", name)
		}
	}
	if n := strings.Count(r.stdout, "\n  ") - 2; n != 12 { // minus the two global flag lines
		t.Errorf("help lists %d commands", n)
	}
	w.must("x", nil, "Usage: msg history <username> [-n 50]", "help", "history")
	w.must("x", nil, "msg test", "version")
	w.expect("x", ExitUsage, "unknown command", "frobnicate")
	w.expect("x", ExitUsage, "unknown command", "help", "frobnicate")
	w.expect("x", ExitUsage, "wrong number of arguments", "send", "bob")
	w.expect("x", ExitUsage, "flag provided but not defined", "contacts", "--bogus")
	w.expect("x", ExitUsage, "", "--bogus")
	if r := w.run("x", nil, "--help"); r.code != 0 {
		t.Fatalf("--help: %+v", r)
	}
	if r := w.run("x", nil, "send", "--help"); r.code != 0 || !strings.Contains(r.stderr, "Usage: msg send") {
		t.Fatalf("send --help: %+v", r)
	}
	if r := w.run("x", nil, "-v", "version"); !strings.Contains(r.stderr, "data directory") {
		t.Fatalf("-v: %+v", r)
	}
	w.expect("x", 1, "invalid server URL", "register", "--server", "ftp://nope", "xavier")
	w.expect("x", 1, "https", "register", "--server", "http://example.com", "xavier")
}

func TestExitCodesAndHome(t *testing.T) {
	cases := map[error]int{
		nil:                  ExitOK,
		commands.Usagef("x"): ExitUsage,
		fmt.Errorf("w: %w", proto.ErrUnreachable): ExitUnreachable,
		keystore.ErrLocked:                        ExitAuth,
		account.ErrNotLoggedIn:                    ExitAuth,
		proto.ErrUnauthorized:                     ExitAuth,
		errors.New("other"):                       ExitError,
	}
	for err, want := range cases {
		if got := ExitCode(err); got != want {
			t.Errorf("ExitCode(%v) = %d, want %d", err, got, want)
		}
	}
	env := func(m map[string]string) func(string) string { return func(k string) string { return m[k] } }
	homes := []struct {
		flag string
		env  map[string]string
		want string
	}{
		{"/f", nil, "/f"},
		{"", map[string]string{"MSG_HOME": "/m"}, "/m"},
		{"", map[string]string{"XDG_DATA_HOME": "/x"}, "/x/msg"},
		{"", map[string]string{"HOME": "/h"}, "/h/.local/share/msg"},
	}
	for _, h := range homes {
		if got := resolveHome(h.flag, env(h.env)); got != h.want {
			t.Errorf("resolveHome(%q, %v) = %q", h.flag, h.env, got)
		}
	}
	if resolveHome("", env(nil)) == "" {
		t.Error("no fallback home")
	}
}
