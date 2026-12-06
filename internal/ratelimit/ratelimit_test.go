package ratelimit

import (
	"fmt"
	"sync"
	"testing"
	"time"
)

// clock is a fake time we move forward by hand.
type clock struct{ t time.Time }

func (c *clock) now() time.Time      { return c.t }
func (c *clock) add(d time.Duration) { c.t = c.t.Add(d) }
func newClock() *clock               { return &clock{time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)} }
func hitN(l *Limiter, key string, n int) {
	for range n {
		l.Hit(key)
	}
}

func TestBlocksAfterMaxThenRecovers(t *testing.T) {
	c := newClock()
	l := New(3, 10*time.Minute, c.now)

	for i := range 3 {
		if ok, _ := l.Allow("a"); !ok {
			t.Fatalf("attempt %d refused too early", i+1)
		}
		l.Hit("a")
		c.add(time.Minute)
	}
	// 3 attempts at 12:00, 12:01, 12:02. Now it's 12:03.
	ok, wait := l.Allow("a")
	if ok || wait != 7*time.Minute {
		t.Fatalf("4th attempt: ok=%v wait=%v, want refused for 7m (until 12:10)", ok, wait)
	}
	// Other keys aren't affected.
	if ok, _ := l.Allow("b"); !ok {
		t.Fatal("one key's attempts blocked another key")
	}
	// At 12:10 the 12:00 attempt drops out of the window: one more is allowed.
	c.add(7 * time.Minute)
	if ok, _ := l.Allow("a"); !ok {
		t.Fatal("still blocked after the window passed")
	}
}

func TestResetClearsAKey(t *testing.T) {
	l := New(2, time.Hour, newClock().now)
	hitN(l, "a", 2)
	l.Reset("a")
	if ok, _ := l.Allow("a"); !ok {
		t.Fatal("reset didn't clear the key")
	}
}

func TestOldKeysAreForgotten(t *testing.T) {
	c := newClock()
	l := New(5, time.Minute, c.now)
	for i := range 10_001 {
		l.Hit(fmt.Sprint("fake", i))
	}
	c.add(2 * time.Minute)
	l.Hit("trigger sweep")
	if n := len(l.hits); n > 1 {
		t.Fatalf("%d stale keys kept in memory", n)
	}
}

// 200 goroutines at once: Take must let exactly 50 through. Run with -race.
func TestTakeIsSafeUnderConcurrency(t *testing.T) {
	l := New(50, time.Hour, nil)
	var wg sync.WaitGroup
	var mu sync.Mutex
	allowed := 0
	for range 200 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if ok, _ := l.Take("k"); ok {
				mu.Lock()
				allowed++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if allowed != 50 {
		t.Fatalf("%d requests allowed, want exactly 50", allowed)
	}
}
