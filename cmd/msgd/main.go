// Command msgd is the MSG relay server. It stores and forwards ciphertext
// only; it never sees keys or plaintext.
//
// Usage:
//
//	msgd serve [flags]     run the relay (applies pending migrations first)
//	msgd migrate [flags]   apply pending database migrations and exit
//	msgd version           print the version
//
// This file only wires things together; the relay lives in internal/server.
package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

	"github.com/Abhinav-DROID-NG/MSG/internal/platform/logging"
	"github.com/Abhinav-DROID-NG/MSG/internal/server"
)

// version is stamped at build time with -ldflags "-X main.version=...".
var version = "dev"

const usage = `msgd - MSG relay server

Usage:
  msgd serve [flags]     run the relay (applies pending migrations first)
  msgd migrate [flags]   apply pending database migrations and exit
  msgd version           print the version

Run "msgd serve -h" for the flags. Every flag has an MSGD_* environment
variable fallback.
`

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr, os.Getenv))
}

func run(args []string, stdout, stderr io.Writer, getenv func(string) string) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, usage)
		return 2
	}
	switch args[0] {
	case "serve":
		return serve(args[1:], stderr, getenv)
	case "migrate":
		return migrate(args[1:], stdout, stderr, getenv)
	case "version":
		fmt.Fprintln(stdout, "msgd", version)
		return 0
	case "help", "-h", "--help":
		fmt.Fprint(stdout, usage)
		return 0
	}
	fmt.Fprintf(stderr, "msgd: unknown command %q\n\n%s", args[0], usage)
	return 2
}

func serve(args []string, stderr io.Writer, getenv func(string) string) int {
	cfg, err := server.LoadConfig(args, getenv, stderr)
	if err != nil {
		fmt.Fprintln(stderr, "msgd:", err)
		return 2
	}
	log, err := logging.New(stderr, cfg.LogLevel, cfg.LogFormat)
	if err != nil {
		fmt.Fprintln(stderr, "msgd:", err)
		return 2
	}
	log.Info("starting msgd", "version", version, "config", cfg.String())
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := server.Run(ctx, cfg, log); err != nil {
		log.Error("msgd failed", "err", err)
		return 1
	}
	return 0
}

func migrate(args []string, stdout, stderr io.Writer, getenv func(string) string) int {
	cfg, err := server.LoadConfig(args, getenv, stderr)
	if err != nil {
		fmt.Fprintln(stderr, "msgd:", err)
		return 2
	}
	applied, ver, err := server.MigrateDB(context.Background(), cfg.DBPath)
	if err != nil {
		fmt.Fprintln(stderr, "msgd: migrate:", err)
		return 1
	}
	fmt.Fprintf(stdout, "applied %d migration(s); schema version %d\n", applied, ver)
	return 0
}
