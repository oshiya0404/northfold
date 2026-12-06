// Package ratelimit slows down password guessing and form spamming.
//
// It uses a "sliding window log": for each key (an email address or an IP
// address) it remembers the times of recent attempts. If there have been
// `max` attempts within the last `window`, the next one is refused until
// the oldest attempt is old enough to drop out of the window.
//
// It lives in memory, which is fine for one server. With several servers
// behind a load balancer the counts would need to be shared (e.g. Redis).
package ratelimit

import (
	"sync"
	"time"
)

type Limiter struct {
	mu     sync.Mutex // many requests at once: one at a time inside the map
	max    int
	window time.Duration
	now    func() time.Time
	hits   map[string][]time.Time // key -> attempt times, oldest first
}

// New allows `max` attempts per key in any `window` of time.
func New(max int, window time.Duration, now func() time.Time) *Limiter {
	if now == nil {
		now = time.Now
	}
	return &Limiter{max: max, window: window, now: now, hits: map[string][]time.Time{}}
}

// recent drops attempts older than the window and returns what's left.
// The caller must hold the lock.
func (l *Limiter) recent(key string, now time.Time) []time.Time {
	times := l.hits[key]
	cut := 0
	for cut < len(times) && !times[cut].After(now.Add(-l.window)) {
		cut++
	}
	times = times[cut:]
	if len(times) == 0 {
		delete(l.hits, key) // forget keys with no recent attempts: memory stays small
	} else {
		l.hits[key] = times
	}
	return times
}

// Allow reports whether `key` may try now. If not, wait says how long
// until it can. It doesn't count as an attempt: call Hit for that.
func (l *Limiter) Allow(key string) (ok bool, wait time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	times := l.recent(key, now)
	if len(times) < l.max {
		return true, 0
	}
	return false, times[0].Add(l.window).Sub(now)
}

// Hit records one attempt for key.
func (l *Limiter) Hit(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	l.hits[key] = append(l.recent(key, now), now)
	// Every so often, sweep out stale keys, so an attacker cycling through
	// millions of fake emails can't make the map grow forever.
	if len(l.hits) > 10_000 {
		for k := range l.hits {
			l.recent(k, now)
		}
	}
}

// Take checks AND records in one step: for limits that count every
// request (signups, reset emails). Doing Allow then Hit separately would
// let two requests arriving together both pass the check ("check-then-act"
// race); holding the lock across both makes that impossible.
func (l *Limiter) Take(key string) (ok bool, wait time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	times := l.recent(key, now)
	if len(times) >= l.max {
		return false, times[0].Add(l.window).Sub(now)
	}
	l.hits[key] = append(times, now)
	return true, 0
}

// Reset forgets a key, e.g. after a successful login.
func (l *Limiter) Reset(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.hits, key)
}
