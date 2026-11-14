package ratelimit

import (
	"fmt"
	"testing"
	"time"
)

type clock struct{ t time.Time }

func (c *clock) now() time.Time          { return c.t }
func (c *clock) advance(d time.Duration) { c.t = c.t.Add(d) }

func newTestWindow(limit int, window time.Duration) (*Window, *clock) {
	c := &clock{t: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	w := New(limit, window)
	w.now = c.now
	return w, c
}

func TestHitAllowsUpToLimitThenReportsWait(t *testing.T) {
	w, c := newTestWindow(3, time.Minute)
	for i := 1; i <= 3; i++ {
		if ok, _ := w.Hit("a"); !ok {
			t.Fatalf("hit %d rejected, limit is 3", i)
		}
	}
	c.advance(20 * time.Second)
	ok, wait := w.Hit("a")
	if ok {
		t.Fatal("4th hit allowed")
	}
	if wait != 40*time.Second {
		t.Errorf("wait = %v, want 40s (rest of the window)", wait)
	}
	if ok, _ := w.Hit("b"); !ok {
		t.Error("another key must have its own count")
	}
}

func TestWindowExpires(t *testing.T) {
	w, c := newTestWindow(1, time.Minute)
	w.Hit("a")
	if ok, _ := w.Hit("a"); ok {
		t.Fatal("2nd hit allowed")
	}
	c.advance(time.Minute)
	if ok, _ := w.Hit("a"); !ok {
		t.Error("hit after the window must start a new one")
	}
}

func TestBlockedDoesNotCountAndResetClears(t *testing.T) {
	w, c := newTestWindow(2, time.Minute)
	for range 5 {
		if blocked, _ := w.Blocked("a"); blocked {
			t.Fatal("Blocked must not record events")
		}
	}
	w.Hit("a")
	w.Hit("a")
	c.advance(15 * time.Second)
	blocked, wait := w.Blocked("a")
	if !blocked || wait != 45*time.Second {
		t.Errorf("Blocked = %v %v, want true 45s", blocked, wait)
	}
	w.Reset("a")
	if blocked, _ := w.Blocked("a"); blocked {
		t.Error("Reset must clear the key")
	}
}

func TestExpiredKeysAreSwept(t *testing.T) {
	w, c := newTestWindow(1, time.Minute)
	for i := range sweepAbove {
		w.Hit(fmt.Sprint(i))
	}
	c.advance(time.Minute)
	w.Hit("new")
	if len(w.counts) != 1 {
		t.Errorf("%d keys left, want 1: expired keys must be dropped", len(w.counts))
	}
}
