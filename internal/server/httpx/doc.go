// Package httpx holds the relay's shared HTTP plumbing: strict JSON
// decoding, error-to-status mapping, the middleware chain, the per-IP rate
// limiter, the authenticated-principal context and the Router that feature
// packages register their routes on.
//
// It must not import feature packages (account, contacts, messaging,
// janitor) or anything under internal/client.
package httpx
