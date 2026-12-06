package store

import (
	"fmt"
	"testing"
	"time"
)

// Benchmarks: `go test -bench=. -benchmem ./internal/store`
// Go runs each one enough times to get a stable "time per operation".

// One market order: a full transaction (order row, cash, holdings, a
// balanced ledger entry) committed to SQLite on disk.
func BenchmarkMarketOrder(b *testing.B) {
	s := newTestDB(b)
	u, _ := s.CreateUser("bench@example.com", "h")
	b.ResetTimer()
	for i := range b.N {
		side := Buy
		if i%2 == 1 {
			side = Sell // alternate so the cash never runs out
		}
		if _, err := s.MarketOrder(u.ID, "AAPL", side, 1, 200_00, time.Now()); err != nil {
			b.Fatal(err)
		}
	}
}

// Reconciling an account with 1,000 ledger entries.
func BenchmarkReconcile1000Entries(b *testing.B) {
	s := newTestDB(b)
	u, _ := s.CreateUser("bench@example.com", "h")
	for i := range 500 {
		s.MarketOrder(u.ID, fmt.Sprintf("S%d", i%20), Buy, 1, 100_00, time.Now())
		s.MarketOrder(u.ID, fmt.Sprintf("S%d", i%20), Sell, 1, 101_00, time.Now())
	}
	b.ResetTimer()
	for range b.N {
		if problems, err := s.Reconcile(u.ID); err != nil || len(problems) > 0 {
			b.Fatal(problems, err)
		}
	}
}
