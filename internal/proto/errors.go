package proto

import (
	"errors"
	"fmt"
)

// Sentinel errors shared by every layer. Wrap them with %w and test them
// with errors.Is.
var (
	ErrInvalid      = errors.New("invalid request")
	ErrUnauthorized = errors.New("unauthorized")
	ErrForbidden    = errors.New("forbidden")
	ErrNotFound     = errors.New("not found")
	ErrConflict     = errors.New("conflict")
	ErrRateLimited  = errors.New("rate limited")
	ErrTooLarge     = errors.New("too large")
	ErrInternal     = errors.New("internal error")
	// ErrUnreachable means the server could not be contacted (client only).
	ErrUnreachable = errors.New("server unreachable")
)

// Error codes used in {"error":{"code","message"}} responses.
const (
	CodeBadRequest   = "bad_request"
	CodeUnauthorized = "unauthorized"
	CodeForbidden    = "forbidden"
	CodeNotFound     = "not_found"
	CodeConflict     = "conflict"
	CodeRateLimited  = "rate_limited"
	CodeTooLarge     = "too_large"
	CodeInternal     = "internal"
)

// CodeFor returns the wire error code for err.
func CodeFor(err error) string {
	switch {
	case errors.Is(err, ErrInvalid):
		return CodeBadRequest
	case errors.Is(err, ErrUnauthorized):
		return CodeUnauthorized
	case errors.Is(err, ErrForbidden):
		return CodeForbidden
	case errors.Is(err, ErrNotFound):
		return CodeNotFound
	case errors.Is(err, ErrConflict):
		return CodeConflict
	case errors.Is(err, ErrRateLimited):
		return CodeRateLimited
	case errors.Is(err, ErrTooLarge):
		return CodeTooLarge
	}
	return CodeInternal
}

// ErrFor returns the sentinel error for a wire error code.
func ErrFor(code string) error {
	switch code {
	case CodeBadRequest:
		return ErrInvalid
	case CodeUnauthorized:
		return ErrUnauthorized
	case CodeForbidden:
		return ErrForbidden
	case CodeNotFound:
		return ErrNotFound
	case CodeConflict:
		return ErrConflict
	case CodeRateLimited:
		return ErrRateLimited
	case CodeTooLarge:
		return ErrTooLarge
	}
	return ErrInternal
}

// Invalidf returns an ErrInvalid wrapped with a formatted reason.
func Invalidf(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalid, fmt.Sprintf(format, args...))
}
