package store

import (
	"sync"
	"testing"
	"time"
)

func TestIdempotencyKeyLifecycle(t *testing.T) {
	s := newTestDB(t)
	u, _ := s.CreateUser("a@example.com", "h")
	now := tradeTime

	if saved, err := s.ReserveKey(u.ID, "k1", "hashA", now); saved != nil || err != nil {
		t.Fatalf("new key: %v %v", saved, err)
	}
	if _, err := s.ReserveKey(u.ID, "k1", "hashA", now); err != ErrKeyInProgress {
		t.Fatalf("same key while running: %v", err)
	}
	s.SaveResponse(u.ID, "k1", 201, []byte(`{"id":7}`))
	saved, err := s.ReserveKey(u.ID, "k1", "hashA", now)
	if err != nil || saved == nil || saved.Status != 201 || string(saved.Body) != `{"id":7}` {
		t.Fatalf("finished key should replay: %+v %v", saved, err)
	}
	if _, err := s.ReserveKey(u.ID, "k1", "hashB", now); err != ErrKeyReused {
		t.Fatalf("same key, different order: %v", err)
	}
	// Keys belong to one user: someone else using "k1" is a new key.
	v, _ := s.CreateUser("b@example.com", "h")
	if saved, err := s.ReserveKey(v.ID, "k1", "hashB", now); saved != nil || err != nil {
		t.Fatalf("other user, same key: %v %v", saved, err)
	}
	// After a day it's forgotten.
	if saved, err := s.ReserveKey(u.ID, "k1", "hashB", now.Add(KeyTTL+time.Minute)); saved != nil || err != nil {
		t.Fatalf("expired key: %v %v", saved, err)
	}
}

func TestReleasedKeyCanRunAgain(t *testing.T) {
	s := newTestDB(t)
	u, _ := s.CreateUser("a@example.com", "h")
	s.ReserveKey(u.ID, "k", "h", tradeTime)
	s.ReleaseKey(u.ID, "k")
	if saved, err := s.ReserveKey(u.ID, "k", "h", tradeTime); saved != nil || err != nil {
		t.Fatalf("released key: %v %v", saved, err)
	}
}

// 20 copies of the same request at the same moment: exactly one may run.
func TestOnlyOneReservationWins(t *testing.T) {
	s := newTestDB(t)
	u, _ := s.CreateUser("a@example.com", "h")
	var wg sync.WaitGroup
	var mu sync.Mutex
	winners := 0
	for range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if saved, err := s.ReserveKey(u.ID, "same", "h", tradeTime); saved == nil && err == nil {
				mu.Lock()
				winners++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if winners != 1 {
		t.Fatalf("%d requests were allowed to run, want exactly 1", winners)
	}
}
