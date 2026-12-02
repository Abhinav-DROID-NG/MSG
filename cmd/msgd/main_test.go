package main

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"
)

func TestRun(t *testing.T) {
	env := func(string) string { return "" }
	db := filepath.Join(t.TempDir(), "msgd.db")
	cases := []struct {
		args []string
		code int
		out  string
	}{
		{nil, 2, "Usage"},
		{[]string{"version"}, 0, "msgd dev"},
		{[]string{"help"}, 0, "Usage"},
		{[]string{"bogus"}, 2, "unknown command"},
		{[]string{"migrate", "-db", db}, 0, "applied 1 migration(s); schema version 1"},
		{[]string{"migrate", "-db", db}, 0, "applied 0 migration(s); schema version 1"},
		{[]string{"migrate", "-bad"}, 2, "flag provided but not defined"},
		{[]string{"migrate", "-db", t.TempDir()}, 1, "migrate:"},
		{[]string{"serve", "-log-level", "loud"}, 2, "unknown level"},
		{[]string{"serve", "-db", t.TempDir(), "-listen", "127.0.0.1:0"}, 1, "msgd failed"},
	}
	for _, c := range cases {
		var out bytes.Buffer
		if code := run(c.args, &out, &out, env); code != c.code || !strings.Contains(out.String(), c.out) {
			t.Errorf("run(%v) = %d, output %q", c.args, code, out.String())
		}
	}
}
