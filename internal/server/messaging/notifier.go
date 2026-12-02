package messaging

import "sync"

// Notifier wakes long-polling inbox requests when a message arrives. Each
// waiting recipient has one channel, created and removed under a mutex;
// Notify closes it, which wakes every waiter for that recipient.
type Notifier struct {
	mu      sync.Mutex
	waiters map[string]*waiter
	done    chan struct{}
	once    sync.Once
}

type waiter struct {
	ch   chan struct{}
	refs int
}

// NewNotifier returns a Notifier.
func NewNotifier() *Notifier {
	return &Notifier{waiters: make(map[string]*waiter), done: make(chan struct{})}
}

// Subscribe returns a channel that is closed by the next Notify for userID.
// The caller must call release when it stops waiting.
func (n *Notifier) Subscribe(userID string) (<-chan struct{}, func()) {
	n.mu.Lock()
	defer n.mu.Unlock()
	w, ok := n.waiters[userID]
	if !ok {
		w = &waiter{ch: make(chan struct{})}
		n.waiters[userID] = w
	}
	w.refs++
	var once sync.Once
	return w.ch, func() {
		once.Do(func() {
			n.mu.Lock()
			defer n.mu.Unlock()
			w.refs--
			if w.refs == 0 && n.waiters[userID] == w {
				delete(n.waiters, userID)
			}
		})
	}
}

// Notify wakes everyone waiting for userID.
func (n *Notifier) Notify(userID string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if w, ok := n.waiters[userID]; ok {
		close(w.ch)
		delete(n.waiters, userID)
	}
}

// Waiting returns the number of recipients with active waiters.
func (n *Notifier) Waiting() int {
	n.mu.Lock()
	defer n.mu.Unlock()
	return len(n.waiters)
}

// Done is closed by Close.
func (n *Notifier) Done() <-chan struct{} { return n.done }

// Close wakes all waiters permanently; used at shutdown.
func (n *Notifier) Close() { n.once.Do(func() { close(n.done) }) }
