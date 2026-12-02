package commands

import (
	"context"
	"fmt"
	"runtime"
)

// Version is "msg version".
type Version struct{}

// Name implements Command.
func (Version) Name() string { return "version" }

// Summary implements Command.
func (Version) Summary() string { return "Show build information" }

// Run implements Command.
func (c Version) Run(_ context.Context, env *Env, args []string) error {
	fs := flags(env, c.Name(), "version", c.Summary())
	if _, err := parse(fs, args, 0, 0); err != nil {
		return err
	}
	fmt.Fprintf(env.Stdout, "msg %s (%s, %s/%s)\n", env.Version, runtime.Version(), runtime.GOOS, runtime.GOARCH)
	return nil
}
