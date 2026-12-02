package commands

import (
	"context"
	"fmt"
)

// Help is "msg help". Commands is filled in by the registry.
type Help struct {
	Commands []Command
}

// Name implements Command.
func (*Help) Name() string { return "help" }

// Summary implements Command.
func (*Help) Summary() string { return "Show help for msg or a command" }

// Run implements Command.
func (c *Help) Run(ctx context.Context, env *Env, args []string) error {
	fs := flags(env, c.Name(), "help [command]", c.Summary())
	pos, err := parse(fs, args, 0, 1)
	if err != nil {
		return err
	}
	if len(pos) == 1 {
		for _, cmd := range c.Commands {
			if cmd.Name() == pos[0] {
				// Every command prints its usage for --help.
				out := *env
				out.Stderr = env.Stdout
				_ = cmd.Run(ctx, &out, []string{"--help"})
				return nil
			}
		}
		return Usagef("unknown command %q", pos[0])
	}
	PrintUsage(env, c.Commands)
	return nil
}

// PrintUsage writes the top-level usage to env.Stdout.
func PrintUsage(env *Env, cmds []Command) {
	fmt.Fprint(env.Stdout, "msg - end-to-end encrypted messenger\n\nUsage: msg [--home DIR] [-v] <command> [arguments]\n\nCommands:\n")
	for _, cmd := range cmds {
		fmt.Fprintf(env.Stdout, "  %-10s %s\n", cmd.Name(), cmd.Summary())
	}
	fmt.Fprint(env.Stdout, "\nGlobal flags:\n  --home DIR  data directory (default $MSG_HOME, $XDG_DATA_HOME/msg or ~/.local/share/msg)\n"+
		"  -v          verbose output\n\nRun \"msg help <command>\" for details.\n")
}
