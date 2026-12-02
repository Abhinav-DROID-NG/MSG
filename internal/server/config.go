package server

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"strings"
	"time"

	"github.com/Abhinav-DROID-NG/MSG/internal/platform/logging"
	"github.com/Abhinav-DROID-NG/MSG/internal/server/account"
)

// Config is the relay configuration. Every field can be set by a flag or by
// the matching MSGD_* environment variable; flags win.
type Config struct {
	Listen             string        // MSGD_LISTEN
	DBPath             string        // MSGD_DB
	TLSCert            string        // MSGD_TLS_CERT
	TLSKey             string        // MSGD_TLS_KEY
	SessionTTL         time.Duration // MSGD_SESSION_TTL
	LogLevel           string        // MSGD_LOG_LEVEL
	LogFormat          string        // MSGD_LOG_FORMAT
	TrustedProxyHeader string        // MSGD_TRUSTED_PROXY_HEADER
}

// DefaultConfig returns the built-in defaults.
func DefaultConfig() Config {
	return Config{
		Listen: "127.0.0.1:8080", DBPath: "msgd.db", SessionTTL: account.DefaultSessionTTL,
		LogLevel: "info", LogFormat: logging.FormatText,
	}
}

// LoadConfig builds a Config from defaults, then the environment, then
// flags in args.
func LoadConfig(args []string, getenv func(string) string, stderr io.Writer) (Config, error) {
	cfg := DefaultConfig()
	fs := flag.NewFlagSet("msgd serve", flag.ContinueOnError)
	fs.SetOutput(stderr)
	str := func(p *string, name, env, usage string) {
		if v := getenv(env); v != "" {
			*p = v
		}
		fs.StringVar(p, name, *p, usage+" (env "+env+")")
	}
	str(&cfg.Listen, "listen", "MSGD_LISTEN", "listen address")
	str(&cfg.DBPath, "db", "MSGD_DB", "SQLite database path")
	str(&cfg.TLSCert, "tls-cert", "MSGD_TLS_CERT", "TLS certificate file (enables HTTPS with -tls-key)")
	str(&cfg.TLSKey, "tls-key", "MSGD_TLS_KEY", "TLS private key file")
	str(&cfg.LogLevel, "log-level", "MSGD_LOG_LEVEL", "log level: debug, info, warn, error")
	str(&cfg.LogFormat, "log-format", "MSGD_LOG_FORMAT", "log format: text or json")
	str(&cfg.TrustedProxyHeader, "trusted-proxy-header", "MSGD_TRUSTED_PROXY_HEADER",
		"client IP header set by a trusted reverse proxy, e.g. X-Forwarded-For")
	if v := getenv("MSGD_SESSION_TTL"); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil {
			return Config{}, fmt.Errorf("MSGD_SESSION_TTL: %w", err)
		}
		cfg.SessionTTL = d
	}
	fs.DurationVar(&cfg.SessionTTL, "session-ttl", cfg.SessionTTL, "session token lifetime (env MSGD_SESSION_TTL)")
	if err := fs.Parse(args); err != nil {
		return Config{}, err
	}
	if fs.NArg() > 0 {
		return Config{}, fmt.Errorf("unexpected arguments: %s", strings.Join(fs.Args(), " "))
	}
	return cfg, cfg.Validate()
}

// Validate checks the configuration.
func (c Config) Validate() error {
	var errs []error
	if _, _, err := net.SplitHostPort(c.Listen); err != nil {
		errs = append(errs, fmt.Errorf("listen: %w", err))
	}
	if c.DBPath == "" {
		errs = append(errs, errors.New("db: must not be empty"))
	}
	if (c.TLSCert == "") != (c.TLSKey == "") {
		errs = append(errs, errors.New("tls-cert and tls-key must be set together"))
	}
	if c.SessionTTL < time.Minute {
		errs = append(errs, errors.New("session-ttl: must be at least 1m"))
	}
	if _, err := logging.ParseLevel(c.LogLevel); err != nil {
		errs = append(errs, err)
	}
	if f := strings.ToLower(c.LogFormat); f != logging.FormatText && f != logging.FormatJSON {
		errs = append(errs, fmt.Errorf("log-format: unknown format %q", c.LogFormat))
	}
	return errors.Join(errs...)
}

// TLS reports whether HTTPS is enabled.
func (c Config) TLS() bool { return c.TLSCert != "" }

// String describes the configuration without secrets. Only whether a TLS
// key is configured is shown, never its location.
func (c Config) String() string {
	key := "unset"
	if c.TLSKey != "" {
		key = "set"
	}
	return fmt.Sprintf("listen=%s db=%s tls_cert=%q tls_key=%s session_ttl=%s log_level=%s log_format=%s trusted_proxy_header=%q",
		c.Listen, c.DBPath, c.TLSCert, key, c.SessionTTL, c.LogLevel, c.LogFormat, c.TrustedProxyHeader)
}
