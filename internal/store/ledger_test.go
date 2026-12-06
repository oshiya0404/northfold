package store

import (
	"testing"

	"github.com/oshiya0404/northfold/internal/rules"
)

// A worked example, small enough to check by hand.
func TestLedgerWorkedExample(t *testing.T) {
	s := newTestDB(t)
	u, _ := s.CreateUser("a@example.com", "h")

	s.MarketOrder(u.ID, "AAPL", Buy, 10, 100_00, tradeTime) // pay $1,000
	s.MarketOrder(u.ID, "AAPL", Buy, 10, 110_00, tradeTime) // pay $1,100: 20 shares, average $105
	s.MarketOrder(u.ID, "AAPL", Sell, 5, 120_00, tradeTime) // get $600 for shares that cost $525: +$75 profit
	s.MarketOrder(u.ID, "AAPL", Sell, 15, 90_00, tradeTime) // get $1,350 for shares that cost $1,575: -$225 loss

	books, err := s.LedgerBalances(u.ID)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]rules.Cents{
		"cash":         99_850_00,   // 100,000 - 1,000 - 1,100 + 600 + 1,350
		"opening":      -100_000_00, // where the money came from
		"realized_pnl": 150_00,      // net LOSS of $150 (+75 - 225); losses are debits (+)
		// "securities:AAPL" is gone: everything was sold, nothing left at cost.
	}
	if len(books) != len(want) {
		t.Fatalf("accounts = %v, want %v", books, want)
	}
	for acct, w := range want {
		if books[acct] != w {
			t.Errorf("%s = %v, want %v", acct, books[acct], w)
		}
	}
	if cash, _ := s.Cash(u.ID); cash != books["cash"] {
		t.Fatalf("balance %v and ledger %v disagree", cash, books["cash"])
	}
}

func TestLedgerTracksReservedMoney(t *testing.T) {
	s := newTestDB(t)
	u, _ := s.CreateUser("a@example.com", "h")
	o, _ := s.LimitOrder(u.ID, "TD", Buy, 10, 50_00, tradeTime)

	books, _ := s.LedgerBalances(u.ID)
	if books["reserved"] != 500_00 || books["cash"] != 99_500_00 {
		t.Fatalf("after placing: %v", books)
	}
	s.CancelOrder(u.ID, o.ID)
	books, _ = s.LedgerBalances(u.ID)
	if books["reserved"] != 0 || books["cash"] != StartingCash {
		t.Fatalf("after cancelling: %v", books)
	}
}

func TestUnbalancedEntryIsRefused(t *testing.T) {
	s := newTestDB(t)
	u, _ := s.CreateUser("a@example.com", "h")
	tx, _ := s.db.Begin()
	defer tx.Rollback()
	err := post(tx, u.ID, tradeTime, "a bug: money from nowhere", 0, line{acctCash, 100}, line{acctOpening, -99})
	if err == nil {
		t.Fatal("an entry that doesn't add up to zero was saved")
	}
}
