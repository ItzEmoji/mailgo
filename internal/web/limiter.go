package web

import (
	"sync"
	"time"
)

const (
	maxFailures   = 10
	failureWindow = 5 * time.Minute
)

// limiter slows down password guessing: after too many failures for one key,
// further attempts wait until the window has passed.
type limiter struct {
	mu       sync.Mutex
	failures map[string]failureCount
	now      func() time.Time
}

type failureCount struct {
	count int
	reset time.Time
}

func newLimiter() *limiter {
	return &limiter{failures: map[string]failureCount{}, now: time.Now}
}

// start counts an attempt as failed until succeed is called. Counting first
// keeps parallel requests from getting around the limit.
func (l *limiter) start(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	for k, f := range l.failures {
		if !now.Before(f.reset) {
			delete(l.failures, k)
		}
	}
	f, ok := l.failures[key]
	if !ok {
		f.reset = now.Add(failureWindow)
	}
	if f.count >= maxFailures {
		return false
	}
	f.count++
	l.failures[key] = f
	return true
}

func (l *limiter) succeed(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.failures, key)
}
