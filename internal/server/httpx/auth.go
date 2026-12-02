package httpx

import (
	"context"
	"strings"
)

// Principal is the authenticated caller of a request.
type Principal struct {
	UserID    string
	SessionID string
}

// Authenticator resolves a bearer token to a Principal. It returns an error
// wrapping proto.ErrUnauthorized for unknown or expired tokens.
type Authenticator interface {
	Authenticate(ctx context.Context, token string) (Principal, error)
}

// AuthFunc adapts a function to Authenticator.
type AuthFunc func(ctx context.Context, token string) (Principal, error)

// Authenticate calls f.
func (f AuthFunc) Authenticate(ctx context.Context, token string) (Principal, error) {
	return f(ctx, token)
}

type principalKey struct{}

// WithPrincipal returns ctx carrying p.
func WithPrincipal(ctx context.Context, p Principal) context.Context {
	return context.WithValue(ctx, principalKey{}, p)
}

// PrincipalFrom returns the authenticated caller. ok is false on public
// routes.
func PrincipalFrom(ctx context.Context) (p Principal, ok bool) {
	p, ok = ctx.Value(principalKey{}).(Principal)
	return p, ok
}

// bearerToken extracts the token from "Authorization: Bearer <token>".
func bearerToken(header string) string {
	scheme, token, ok := strings.Cut(header, " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") {
		return ""
	}
	return strings.TrimSpace(token)
}
