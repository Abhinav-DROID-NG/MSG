//go:build !linux && !darwin

package term

import "errors"

// IsTerminal reports false: terminal detection is only implemented for
// Linux and macOS. Use MSG_PASSWORD_FILE on other systems.
func IsTerminal(uintptr) bool { return false }

func disableEcho(uintptr) (func(), error) {
	return nil, errors.New("term: echo control is not supported on this platform")
}
