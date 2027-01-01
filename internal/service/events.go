package service

import "sync"

// events tells IMAP sessions and open web pages that a mailbox has changed.
// A signal carries no data: receivers read the current state from the store.
type events struct {
	mu   sync.Mutex
	subs map[int64]map[chan struct{}]struct{}
}

// Subscribe returns a channel that receives a signal after each change of the
// mailbox. Signals that arrive while one is pending are merged. Call the
// returned function when done.
func (e *events) Subscribe(mailboxID int64) (<-chan struct{}, func()) {
	ch := make(chan struct{}, 1)
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.subs == nil {
		e.subs = map[int64]map[chan struct{}]struct{}{}
	}
	if e.subs[mailboxID] == nil {
		e.subs[mailboxID] = map[chan struct{}]struct{}{}
	}
	e.subs[mailboxID][ch] = struct{}{}
	return ch, func() {
		e.mu.Lock()
		defer e.mu.Unlock()
		delete(e.subs[mailboxID], ch)
		if len(e.subs[mailboxID]) == 0 {
			delete(e.subs, mailboxID)
		}
	}
}

func (e *events) publish(mailboxID int64) {
	e.mu.Lock()
	defer e.mu.Unlock()
	for ch := range e.subs[mailboxID] {
		select {
		case ch <- struct{}{}:
		default: // a signal is already pending
		}
	}
}
