package cli

import (
	"errors"

	"github.com/Abhinav-DROID-NG/MSG/internal/cli/commands"
	"github.com/Abhinav-DROID-NG/MSG/internal/client/account"
	"github.com/Abhinav-DROID-NG/MSG/internal/client/keystore"
	"github.com/Abhinav-DROID-NG/MSG/internal/mcrypto"
	"github.com/Abhinav-DROID-NG/MSG/internal/proto"
)

// ExitCode maps an error to the process exit code.
func ExitCode(err error) int {
	switch {
	case err == nil:
		return ExitOK
	case errors.Is(err, commands.ErrUsage):
		return ExitUsage
	case errors.Is(err, proto.ErrUnreachable):
		return ExitUnreachable
	case errors.Is(err, keystore.ErrNoKeystore), errors.Is(err, keystore.ErrLocked),
		errors.Is(err, account.ErrNotLoggedIn), errors.Is(err, mcrypto.ErrWrongPassword),
		errors.Is(err, proto.ErrUnauthorized):
		return ExitAuth
	}
	return ExitError
}

// explain adds a next step to errors that have an obvious one.
func explain(err error, cmd string) string {
	msg := err.Error()
	switch {
	case errors.Is(err, account.ErrNotLoggedIn):
		return msg + "; run: msg login <username>"
	case errors.Is(err, keystore.ErrNoKeystore) && cmd != "login":
		return msg + "; create an account with: msg register <username>"
	case errors.Is(err, proto.ErrUnauthorized) && cmd != "login" && cmd != "register":
		return "the server rejected the session (expired or revoked); run: msg login <username>"
	case errors.Is(err, proto.ErrUnreachable):
		return "cannot reach the server: " + msg
	}
	return msg
}
