// Package ratelimit counts events per key in fixed time windows.
//
// State is in memory, so limits are per process: one instance enforces them
// exactly, several instances would each allow the full rate. It has no
// framework imports so both the HTTP middleware and use cases can use it.
package ratelimit

import (
	"sync"
	"time"
)

// sweepAbove is the map size at which expired keys are dropped, so keys that
// are never seen again (one-off IPs, mistyped emails) do not accumulate.
const sweepAbove = 1024

type count struct {
	start time.Time
	n     int
}

// Window allows up to limit events per key within each window, counted from
// the key's first event.
type Window struct {
	mu     sync.Mutex
	limit  int
	window time.Duration
	counts map[string]*count
	now    func() time.Time
}

func New(limit int, window time.Duration) *Window {
	return &Window{limit: limit, window: window, counts: map[string]*count{}, now: time.Now}
}

// current returns key's live count, starting a new window if the old one
// has expired. Callers hold mu.
func (w *Window) current(key string, now time.Time) *count {
	c := w.counts[key]
	if c != nil && now.Sub(c.start) < w.window {
		return c
	}
	if len(w.counts) >= sweepAbove {
		for k, old := range w.counts {
			if now.Sub(old.start) >= w.window {
				delete(w.counts, k)
			}
		}
	}
	c = &count{start: now}
	w.counts[key] = c
	return c
}

// Hit records one event for key. It reports false, with the time left in
// the window, when the event goes over the limit.
func (w *Window) Hit(key string) (bool, time.Duration) {
	w.mu.Lock()
	defer w.mu.Unlock()
	now := w.now()
	c := w.current(key, now)
	c.n++
	if c.n > w.limit {
		return false, c.start.Add(w.window).Sub(now)
	}
	return true, 0
}

// Blocked reports whether key has already used its limit in the current
// window, without recording an event.
func (w *Window) Blocked(key string) (bool, time.Duration) {
	w.mu.Lock()
	defer w.mu.Unlock()
	now := w.now()
	c := w.counts[key]
	if c == nil || now.Sub(c.start) >= w.window || c.n < w.limit {
		return false, 0
	}
	return true, c.start.Add(w.window).Sub(now)
}

// Reset forgets key, e.g. after a successful login.
func (w *Window) Reset(key string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	delete(w.counts, key)
}
