// Package clock abstracts time so behaviour that depends on it (expiry,
// lockouts, retention, long-poll timeouts) can be tested deterministically.
//
// This package must not import any other MSG package.
package clock

import (
	"sync"
	"time"
)

// Clock tells the time and creates timers and tickers.
type Clock interface {
	Now() time.Time
	// After returns a channel that receives the time once d has elapsed.
	// The returned stop function releases resources if called early.
	After(d time.Duration) (<-chan time.Time, func())
	// NewTicker returns a ticker firing every d.
	NewTicker(d time.Duration) Ticker
}

// Ticker delivers ticks on C until Stop is called.
type Ticker interface {
	C() <-chan time.Time
	Stop()
}

// Millis returns t as unix milliseconds, the storage format for timestamps.
func Millis(t time.Time) int64 { return t.UnixMilli() }

// Real is the wall clock.
type Real struct{}

// Now returns time.Now().
func (Real) Now() time.Time { return time.Now() }

// After wraps time.NewTimer.
func (Real) After(d time.Duration) (<-chan time.Time, func()) {
	t := time.NewTimer(d)
	return t.C, func() { t.Stop() }
}

// NewTicker wraps time.NewTicker.
func (Real) NewTicker(d time.Duration) Ticker { return realTicker{time.NewTicker(d)} }

type realTicker struct{ t *time.Ticker }

// C returns the tick channel.
func (r realTicker) C() <-chan time.Time { return r.t.C }

// Stop stops the ticker.
func (r realTicker) Stop() { r.t.Stop() }

// Fake is a manually advanced clock for tests. The zero value is not usable;
// create one with NewFake.
type Fake struct {
	mu      sync.Mutex
	now     time.Time
	waiters []*fakeWaiter
}

type fakeWaiter struct {
	at     time.Time
	period time.Duration // zero for one-shot timers
	ch     chan time.Time
	done   bool
}

// NewFake returns a fake clock set to t.
func NewFake(t time.Time) *Fake { return &Fake{now: t} }

// Now returns the fake time.
func (f *Fake) Now() time.Time {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.now
}

// After fires once the fake time has been advanced by at least d.
func (f *Fake) After(d time.Duration) (<-chan time.Time, func()) {
	w := f.add(d, 0)
	return w.ch, func() { f.stop(w) }
}

// NewTicker returns a ticker that fires each time the fake time passes a
// multiple of d. Ticks are dropped if the receiver is not keeping up.
func (f *Fake) NewTicker(d time.Duration) Ticker {
	if d <= 0 {
		panic("clock: non-positive ticker interval")
	}
	return &fakeTicker{f: f, w: f.add(d, d)}
}

// Waiters reports how many timers and tickers are pending. Tests use it to
// wait until code under test has started waiting.
func (f *Fake) Waiters() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.waiters)
}

// Advance moves the fake time forward and fires due timers and tickers.
func (f *Fake) Advance(d time.Duration) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.now = f.now.Add(d)
	kept := f.waiters[:0]
	for _, w := range f.waiters {
		for !w.done && !w.at.After(f.now) {
			select {
			case w.ch <- f.now:
			default:
			}
			if w.period == 0 {
				w.done = true
			} else {
				w.at = w.at.Add(w.period)
			}
		}
		if !w.done {
			kept = append(kept, w)
		}
	}
	f.waiters = kept
}

func (f *Fake) add(d, period time.Duration) *fakeWaiter {
	f.mu.Lock()
	defer f.mu.Unlock()
	w := &fakeWaiter{at: f.now.Add(d), period: period, ch: make(chan time.Time, 1)}
	if d <= 0 {
		w.ch <- f.now
		w.done = true
		return w
	}
	f.waiters = append(f.waiters, w)
	return w
}

func (f *Fake) stop(w *fakeWaiter) {
	f.mu.Lock()
	defer f.mu.Unlock()
	w.done = true
	for i, x := range f.waiters {
		if x == w {
			f.waiters = append(f.waiters[:i], f.waiters[i+1:]...)
			return
		}
	}
}

type fakeTicker struct {
	f *Fake
	w *fakeWaiter
}

// C returns the tick channel.
func (t *fakeTicker) C() <-chan time.Time { return t.w.ch }

// Stop removes the ticker from the fake clock.
func (t *fakeTicker) Stop() { t.f.stop(t.w) }
