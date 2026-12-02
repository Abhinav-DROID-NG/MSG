package commands

import (
	"bytes"
	"errors"
	"flag"
	"strings"
	"testing"
	"time"

	"github.com/Abhinav-DROID-NG/MSG/internal/client/messaging"
)

func TestSanitize(t *testing.T) {
	cases := map[string]string{
		"plain":               "plain",
		"tab\tok":             "tab\tok",
		"two\nlines":          "two\n    lines",
		"esc \x1b[31mred":     "esc �[31mred",
		"bell\a and \x9b CSI": "bell� and � CSI",
		"rtl ‮evil‬!":         "rtl �evil�!",
		"emoji 👋🏽":            "emoji 👋🏽",
	}
	for in, want := range cases {
		if got := Sanitize(in); got != want {
			t.Errorf("Sanitize(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestFormatMessage(t *testing.T) {
	m := messaging.Message{Peer: "bob", Text: "hi", SentAt: time.Date(2026, 1, 2, 3, 4, 0, 0, time.Local)}
	if got := FormatMessage(m, "alice", false); got != "2026-01-02 03:04 bob: hi" {
		t.Errorf("incoming = %q", got)
	}
	m.Outgoing = true
	if got := FormatMessage(m, "alice", true); got != "2026-01-02 03:04 \x1b[1malice\x1b[0m: hi" {
		t.Errorf("outgoing colored = %q", got)
	}
}

func TestParseInterspersed(t *testing.T) {
	env := &Env{Stderr: &bytes.Buffer{}}
	cases := []struct {
		args []string
		pos  []string
		n    int
	}{
		{[]string{"bob", "-n", "5"}, []string{"bob"}, 5},
		{[]string{"-n", "5", "bob"}, []string{"bob"}, 5},
		{[]string{"bob", "--", "-n", "7"}, []string{"bob", "-n", "7"}, 50},
		{[]string{"a", "b", "c"}, []string{"a", "b", "c"}, 50},
	}
	for _, c := range cases {
		fs := flags(env, "x", "x", "x")
		n := fs.Int("n", 50, "")
		pos, err := parse(fs, c.args, 1, -1)
		if err != nil || strings.Join(pos, ",") != strings.Join(c.pos, ",") || *n != c.n {
			t.Errorf("parse(%v) = %v n=%d err=%v", c.args, pos, *n, err)
		}
	}
	fs := flags(env, "x", "x", "x")
	if _, err := parse(fs, []string{"a", "b"}, 1, 1); !errors.Is(err, ErrUsage) {
		t.Errorf("too many args: %v", err)
	}
	fs = flags(env, "x", "x", "x")
	if _, err := parse(fs, []string{"-h"}, 0, 0); !IsHelp(err) {
		t.Errorf("-h: %v", err)
	}
	if !IsHelp(flag.ErrHelp) || IsHelp(errors.New("x")) {
		t.Error("IsHelp wrong")
	}
}
