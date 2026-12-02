// Package janitor runs the relay's retention jobs: it deletes expired
// sessions and queued messages older than their expiry (30 days).
//
// It must not import other feature packages or anything under
// internal/client.
package janitor
