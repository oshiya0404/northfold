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

func TestStatementAndRealizedPnL(t *testing.T) {
	s := newTestDB(t)
	u, _ := s.CreateUser("a@example.com", "h")
	s.MarketOrder(u.ID, "AAPL", Buy, 10, 100_00, tradeTime)
	s.MarketOrder(u.ID, "AAPL", Sell, 4, 125_00, tradeTime) // sold $400 of cost for $500

	if pnl, _ := s.RealizedPnL(u.ID); pnl != 100_00 {
		t.Fatalf("realized = %v, want +$100", pnl)
	}
	entries, err := s.LedgerEntries(u.ID, 10)
	if err != nil {
		t.Fatal(err)
	}
	// Newest first: the sale, the buy, then the opening $100k.
	if len(entries) != 3 || entries[0].Memo != "Sell 4 AAPL at $125.00" || entries[2].Memo[:7] != "Opening" {
		t.Fatalf("entries = %+v", entries)
	}
	if len(entries[0].Lines) != 3 || entries[0].OrderID == nil {
		t.Fatalf("a sale has 3 lines (cash, shares, profit) and points at its order: %+v", entries[0])
	}
	for _, e := range entries {
		var sum rules.Cents
		for _, l := range e.Lines {
			sum += l.Amount
		}
		if sum != 0 {
			t.Fatalf("entry %q adds up to %v", e.Memo, sum)
		}
	}
	if problems, _ := s.Reconcile(u.ID); len(problems) != 0 {
		t.Fatalf("books don't reconcile: %v", problems)
	}
}

// Reconcile must actually notice when something is wrong: tamper with the
// balance directly (as a bug or a bad manual edit might) and check.
func TestReconcileCatchesTampering(t *testing.T) {
	s := newTestDB(t)
	u, _ := s.CreateUser("a@example.com", "h")
	s.MarketOrder(u.ID, "TD", Buy, 10, 60_00, tradeTime)

	s.db.Exec(`UPDATE paper_cash SET cash_cents = cash_cents + 1 WHERE user_id = ?`, u.ID) // one cent from nowhere
	s.db.Exec(`DELETE FROM holdings WHERE user_id = ?`, u.ID)                              // shares vanish

	problems, err := s.Reconcile(u.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(problems) != 2 {
		t.Fatalf("problems = %v, want the 1-cent cash difference and the missing shares", problems)
	}
	t.Logf("found: %v", problems)
}
