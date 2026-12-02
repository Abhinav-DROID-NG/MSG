package account

import (
	"sync"
	"time"
)

// Lockout policy: after maxFailures failed logins a username is locked for
// lockDuration. Failure counts older than failureWindow are forgotten.
const (
	maxFailures   = 5
	lockDuration  = time.Minute
	failureWindow = 15 * time.Minute
	maxTracked    = 10_000
)

// lockout tracks failed logins per username in memory.
type lockout struct {
	mu      sync.Mutex
	entries map[string]*lockEntry
}

type lockEntry struct {
	failures    int
	lastFailure time.Time
	lockedUntil time.Time
}

func newLockout() *lockout { return &lockout{entries: make(map[string]*lockEntry)} }

// locked returns how long username stays locked, or 0.
func (l *lockout) locked(username string, now time.Time) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	e, ok := l.entries[username]
	if !ok || !now.Before(e.lockedUntil) {
		return 0
	}
	return e.lockedUntil.Sub(now)
}

// fail records a failed login.
func (l *lockout) fail(username string, now time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	e, ok := l.entries[username]
	if !ok {
		if len(l.entries) >= maxTracked {
			l.prune(now)
		}
		e = &lockEntry{}
		l.entries[username] = e
	}
	if now.Sub(e.lastFailure) > failureWindow {
		e.failures = 0
	}
	e.failures++
	e.lastFailure = now
	if e.failures >= maxFailures {
		e.lockedUntil = now.Add(lockDuration)
		e.failures = 0
	}
}

// succeed clears the failures for username.
func (l *lockout) succeed(username string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.entries, username)
}

// prune drops stale entries. Callers hold mu.
func (l *lockout) prune(now time.Time) {
	for k, e := range l.entries {
		if now.Sub(e.lastFailure) > failureWindow && !now.Before(e.lockedUntil) {
			delete(l.entries, k)
		}
	}
}
