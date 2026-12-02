package logging

import (
	"bytes"
	"fmt"
	"strings"
	"testing"
)

func TestParseLevel(t *testing.T) {
	for _, ok := range []string{"", "debug", "INFO", "warn", "warning", "error"} {
		if _, err := ParseLevel(ok); err != nil {
			t.Errorf("ParseLevel(%q): %v", ok, err)
		}
	}
	if _, err := ParseLevel("loud"); err == nil {
		t.Error("accepted unknown level")
	}
}

func TestNewFormatsAndRedaction(t *testing.T) {
	for _, format := range []string{"text", "json", ""} {
		var buf bytes.Buffer
		log, err := New(&buf, "debug", format)
		if err != nil {
			t.Fatal(err)
		}
		log.Info("hello", "password", "hunter2", "Token", "mst_abc", "user", "alice",
			"wrapped", Redacted("s3cret"), Redact("other"))
		out := buf.String()
		for _, secret := range []string{"hunter2", "mst_abc", "s3cret"} {
			if strings.Contains(out, secret) {
				t.Errorf("%s: secret %q leaked: %s", format, secret, out)
			}
		}
		if !strings.Contains(out, "alice") || !strings.Contains(out, "[REDACTED]") {
			t.Errorf("%s: unexpected output %s", format, out)
		}
	}
	if _, err := New(&bytes.Buffer{}, "info", "xml"); err == nil {
		t.Error("accepted unknown format")
	}
	if _, err := New(&bytes.Buffer{}, "nope", "text"); err == nil {
		t.Error("accepted unknown level")
	}
}

func TestRedactedStringAndDiscard(t *testing.T) {
	if s := fmt.Sprintf("%s %v", Redacted("x"), Redacted("y")); s != "[REDACTED] [REDACTED]" {
		t.Fatalf("got %q", s)
	}
	if !IsSensitiveKey("PASSWORD") || IsSensitiveKey("user") {
		t.Fatal("IsSensitiveKey wrong")
	}
	Discard().Info("dropped", "k", "v")
}
