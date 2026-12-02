// Package logging builds the slog loggers used by msgd and msg and provides
// helpers that keep secrets out of logs.
//
// This package must not import any other MSG package.
package logging

import (
	"fmt"
	"io"
	"log/slog"
	"strings"
)

// Formats accepted by New.
const (
	FormatText = "text"
	FormatJSON = "json"
)

// ParseLevel converts debug, info, warn or error into a slog.Level.
func ParseLevel(s string) (slog.Level, error) {
	switch strings.ToLower(s) {
	case "debug":
		return slog.LevelDebug, nil
	case "", "info":
		return slog.LevelInfo, nil
	case "warn", "warning":
		return slog.LevelWarn, nil
	case "error":
		return slog.LevelError, nil
	}
	return 0, fmt.Errorf("logging: unknown level %q", s)
}

// New returns a logger writing to w in the given format ("text" or "json")
// at the given level.
func New(w io.Writer, level, format string) (*slog.Logger, error) {
	lvl, err := ParseLevel(level)
	if err != nil {
		return nil, err
	}
	opts := &slog.HandlerOptions{Level: lvl, ReplaceAttr: redactAttr}
	switch strings.ToLower(format) {
	case "", FormatText:
		return slog.New(slog.NewTextHandler(w, opts)), nil
	case FormatJSON:
		return slog.New(slog.NewJSONHandler(w, opts)), nil
	}
	return nil, fmt.Errorf("logging: unknown format %q", format)
}

// Discard returns a logger that drops everything; useful in tests.
func Discard() *slog.Logger { return slog.New(slog.DiscardHandler) }

// Redacted wraps a secret so that it is never written to a log.
type Redacted string

// LogValue implements slog.LogValuer.
func (Redacted) LogValue() slog.Value { return slog.StringValue(redactedText) }

// String implements fmt.Stringer so %s and %v also hide the value.
func (Redacted) String() string { return redactedText }

const redactedText = "[REDACTED]"

// Redact returns an attribute whose value is always "[REDACTED]".
func Redact(key string) slog.Attr { return slog.String(key, redactedText) }

// IsSensitiveKey reports whether a log attribute key is always redacted.
func IsSensitiveKey(k string) bool {
	switch strings.ToLower(k) {
	case "password", "token", "authorization", "secret", "key", "text", "body":
		return true
	}
	return false
}

func redactAttr(_ []string, a slog.Attr) slog.Attr {
	if IsSensitiveKey(a.Key) {
		return slog.String(a.Key, redactedText)
	}
	return a
}
