package auth

import (
	"sync"
	"time"
)

// Limiter is a fixed-window counter keyed by arbitrary strings (IP, username).
// shortcut: in-memory, so limits reset on restart and are per-process; move to
// Mongo if Pinakes ever runs more than one backend instance.
type Limiter struct {
	mu     sync.Mutex
	max    int
	window time.Duration
	now    func() time.Time
	hits   map[string]window
}

type window struct {
	start time.Time
	count int
}

func NewLimiter(max int, per time.Duration) *Limiter {
	return &Limiter{max: max, window: per, now: time.Now, hits: map[string]window{}}
}

// Allow records one attempt for every key and reports whether all are within limit.
func (l *Limiter) Allow(keys ...string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	if len(l.hits) > 10_000 { // bound memory under a spray attack
		for k, w := range l.hits {
			if now.Sub(w.start) >= l.window {
				delete(l.hits, k)
			}
		}
	}
	ok := true
	for _, k := range keys {
		w := l.hits[k]
		if now.Sub(w.start) >= l.window {
			w = window{start: now}
		}
		w.count++
		l.hits[k] = w
		if w.count > l.max {
			ok = false
		}
	}
	return ok
}

// Reset clears keys, e.g. the username after a successful login.
func (l *Limiter) Reset(keys ...string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, k := range keys {
		delete(l.hits, k)
	}
}
