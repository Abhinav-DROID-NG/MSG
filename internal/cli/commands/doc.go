// Package commands holds one file per msg subcommand. Each command
// implements Command and receives everything it needs through Env, which
// internal/cli/app.go builds. Commands parse their own flags with a
// flag.FlagSet and never construct services themselves.
//
// It must not import anything under internal/server, and each file uses at
// most one client feature package.
package commands
