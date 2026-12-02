package cli

import (
	"fmt"
	"os"
	"strings"

	"github.com/Abhinav-DROID-NG/MSG/internal/cli/term"
	"github.com/Abhinav-DROID-NG/MSG/internal/client/keystore"
	"github.com/Abhinav-DROID-NG/MSG/internal/mcrypto"
	"github.com/Abhinav-DROID-NG/MSG/internal/proto"
)

// password reads MSG_PASSWORD_FILE if set, otherwise prompts on the
// terminal without echo. Passwords are never taken from arguments or plain
// environment variables.
func (a *app) password(prompt string, confirm bool) (string, error) {
	if path := a.cfg.Getenv("MSG_PASSWORD_FILE"); path != "" {
		b, err := os.ReadFile(path)
		if err != nil {
			return "", fmt.Errorf("read MSG_PASSWORD_FILE: %w", err)
		}
		defer mcrypto.Wipe(b)
		line, _, _ := strings.Cut(string(b), "\n")
		return strings.TrimSuffix(line, "\r"), nil
	}
	f, ok := a.cfg.Stdin.(*os.File)
	if !ok || !term.IsTerminal(f.Fd()) {
		return "", fmt.Errorf("%w: cannot ask for a password because standard input is not a terminal (set MSG_PASSWORD_FILE)", keystore.ErrLocked)
	}
	fmt.Fprint(a.cfg.Stderr, prompt)
	pw, err := term.ReadPassword(f)
	fmt.Fprintln(a.cfg.Stderr)
	if err != nil || !confirm {
		return pw, err
	}
	fmt.Fprint(a.cfg.Stderr, "Repeat password: ")
	again, err := term.ReadPassword(f)
	fmt.Fprintln(a.cfg.Stderr)
	if err != nil {
		return "", err
	}
	if again != pw {
		return "", proto.Invalidf("passwords do not match")
	}
	return pw, nil
}

func isTerminal(v any) bool {
	f, ok := v.(*os.File)
	return ok && term.IsTerminal(f.Fd())
}
