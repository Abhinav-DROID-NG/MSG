package commands

import (
	"fmt"
	"io"
	"strings"
	"sync"
	"unicode"

	"github.com/Abhinav-DROID-NG/MSG/internal/client/messaging"
)

// timeLayout is used for message timestamps (local time).
const timeLayout = "2006-01-02 15:04"

// Sanitize replaces control characters (other than newline and tab) so that
// message text from other users cannot inject terminal escape sequences.
// Continuation lines are indented.
func Sanitize(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r == '\n':
			b.WriteString("\n    ")
		case r == '\t':
			b.WriteRune(r)
		case unicode.IsControl(r) || isBidiControl(r):
			b.WriteRune(unicode.ReplacementChar)
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// isBidiControl reports Unicode bidirectional override and isolate
// characters, which can make displayed text read differently.
func isBidiControl(r rune) bool {
	return (r >= '\u202A' && r <= '\u202E') || (r >= '\u2066' && r <= '\u2069')
}

// FormatMessage renders one message as "time sender: text".
func FormatMessage(m messaging.Message, self string, color bool) string {
	sender := m.Peer
	if m.Outgoing {
		sender = self
	}
	if color {
		sender = "\x1b[1m" + sender + "\x1b[0m"
	}
	return fmt.Sprintf("%s %s: %s", m.SentAt.Local().Format(timeLayout), sender, Sanitize(m.Text))
}

// syncWriter serializes writes from several goroutines.
type syncWriter struct {
	mu sync.Mutex
	w  io.Writer
}

func (s *syncWriter) printf(format string, args ...any) {
	s.mu.Lock()
	defer s.mu.Unlock()
	fmt.Fprintf(s.w, format, args...)
}
