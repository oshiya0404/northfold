package store

import (
	"fmt"
	"testing"
	"time"
)

func TestWatchlistAddRemoveOrder(t *testing.T) {
	s := newTestDB(t)
	u, _ := s.CreateUser("a@example.com", "h")
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)

	s.AddToWatchlist(u.ID, "SPY", now)
	s.AddToWatchlist(u.ID, "AAPL", now.Add(time.Minute))
	if err := s.AddToWatchlist(u.ID, "SPY", now.Add(2*time.Minute)); err != nil {
		t.Fatalf("adding twice should be fine: %v", err)
	}
	got, _ := s.Watchlist(u.ID)
	if fmt.Sprint(got) != "[SPY AAPL]" {
		t.Fatalf("watchlist = %v, want [SPY AAPL] (oldest first, no duplicates)", got)
	}

	if err := s.RemoveFromWatchlist(u.ID, "SPY"); err != nil {
		t.Fatal(err)
	}
	if err := s.RemoveFromWatchlist(u.ID, "SPY"); err != ErrNotFound {
		t.Fatalf("removing twice: %v", err)
	}
}

func TestWatchlistLimit(t *testing.T) {
	s := newTestDB(t)
	u, _ := s.CreateUser("a@example.com", "h")
	now := time.Now()
	for i := 0; i < MaxWatchlist; i++ {
		if err := s.AddToWatchlist(u.ID, fmt.Sprintf("S%c%c", 'A'+i/26, 'A'+i%26), now); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.AddToWatchlist(u.ID, "ONEMORE", now); err != ErrWatchlistFull {
		t.Fatalf("21st symbol: %v, want ErrWatchlistFull", err)
	}
	if err := s.AddToWatchlist(u.ID, "SAA", now); err != nil {
		t.Fatalf("re-adding an existing symbol on a full list should be fine: %v", err)
	}
}

func TestWatchlistsArePerUser(t *testing.T) {
	s := newTestDB(t)
	alice, _ := s.CreateUser("alice@example.com", "h")
	bob, _ := s.CreateUser("bob@example.com", "h")
	s.AddToWatchlist(alice.ID, "NVDA", time.Now())
	if got, _ := s.Watchlist(bob.ID); len(got) != 0 {
		t.Fatalf("Bob sees Alice's watchlist: %v", got)
	}
	if err := s.RemoveFromWatchlist(bob.ID, "NVDA"); err != ErrNotFound {
		t.Fatal("Bob removed something from Alice's list")
	}
}
