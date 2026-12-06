package store

import (
	"testing"
	"time"

	"github.com/oshiya0404/northfold/internal/rules"
)

var tradeTime = time.Date(2026, 12, 7, 15, 0, 0, 0, time.UTC)

func TestNewUserHasStartingCash(t *testing.T) {
	s := newTestDB(t)
	u, _ := s.CreateUser("a@example.com", "h")
	if c, _ := s.Cash(u.ID); c != StartingCash {
		t.Fatalf("cash = %v, want $100,000", c)
	}
}

func TestBuyThenSell(t *testing.T) {
	s := newTestDB(t)
	u, _ := s.CreateUser("a@example.com", "h")

	// Buy 10 at $100, then 10 more at $110: average cost $105.
	if _, err := s.MarketOrder(u.ID, "AAPL", Buy, 10, 100_00, tradeTime); err != nil {
		t.Fatal(err)
	}
	o, err := s.MarketOrder(u.ID, "AAPL", Buy, 10, 110_00, tradeTime)
	if err != nil || o.Status != "filled" || *o.FillPrice != 110_00 {
		t.Fatalf("order %+v, err %v", o, err)
	}
	h, _ := s.Holdings(u.ID)
	if len(h) != 1 || h[0].Quantity != 20 || h[0].AvgCost != 105_00 {
		t.Fatalf("holdings = %+v, want 20 AAPL at $105", h)
	}
	if c, _ := s.Cash(u.ID); c != StartingCash-2_100_00 {
		t.Fatalf("cash = %v after spending $2,100", c)
	}

	// Sell 5 at $120: cash goes up $600, average cost stays $105.
	s.MarketOrder(u.ID, "AAPL", Sell, 5, 120_00, tradeTime)
	h, _ = s.Holdings(u.ID)
	if h[0].Quantity != 15 || h[0].AvgCost != 105_00 {
		t.Fatalf("after selling 5: %+v", h)
	}
	// Sell the rest: the holding disappears.
	s.MarketOrder(u.ID, "AAPL", Sell, 15, 120_00, tradeTime)
	if h, _ = s.Holdings(u.ID); len(h) != 0 {
		t.Fatalf("sold out but still holding %+v", h)
	}
	if c, _ := s.Cash(u.ID); c != StartingCash+300_00 {
		t.Fatalf("cash = %v, want $100,300 (bought $2,100, sold $2,400)", c)
	}

	orders, _ := s.Orders(u.ID, 10)
	if len(orders) != 4 || orders[0].Side != Sell || orders[0].Quantity != 15 {
		t.Fatalf("orders (newest first) = %+v", orders)
	}
}

func TestCannotOverspendOrOversell(t *testing.T) {
	s := newTestDB(t)
	u, _ := s.CreateUser("a@example.com", "h")

	if _, err := s.MarketOrder(u.ID, "NVDA", Buy, 1001, 100_00, tradeTime); err != ErrNotEnoughCash {
		t.Fatalf("buying $100,100 with $100,000: %v", err)
	}
	if _, err := s.MarketOrder(u.ID, "NVDA", Sell, 1, 100_00, tradeTime); err != ErrNotEnoughShares {
		t.Fatalf("selling shares you don't own: %v", err)
	}
	// A failed order changes nothing: no cash moved, no order saved.
	if c, _ := s.Cash(u.ID); c != StartingCash {
		t.Fatalf("cash changed to %v after failed orders", c)
	}
	if o, _ := s.Orders(u.ID, 10); len(o) != 0 {
		t.Fatalf("failed orders were saved: %+v", o)
	}
	// Spending exactly everything is allowed.
	if _, err := s.MarketOrder(u.ID, "NVDA", Buy, 1000, 100_00, tradeTime); err != nil {
		t.Fatal(err)
	}
	if c, _ := s.Cash(u.ID); c != 0 {
		t.Fatalf("cash = %v, want $0", c)
	}
}

func TestBadOrders(t *testing.T) {
	s := newTestDB(t)
	u, _ := s.CreateUser("a@example.com", "h")
	for _, o := range []struct {
		side  Side
		qty   int64
		price rules.Cents
	}{{"hold", 1, 100}, {Buy, 0, 100}, {Buy, -5, 100}, {Buy, MaxShares + 1, 1}, {Buy, 1, 0}} {
		if _, err := s.MarketOrder(u.ID, "AAPL", o.side, o.qty, o.price, tradeTime); err != ErrBadOrder {
			t.Errorf("%+v: got %v, want ErrBadOrder", o, err)
		}
	}
}

func TestUsersHaveSeparatePortfolios(t *testing.T) {
	s := newTestDB(t)
	a, _ := s.CreateUser("a@example.com", "h")
	b, _ := s.CreateUser("b@example.com", "h")
	s.MarketOrder(a.ID, "TD", Buy, 10, 60_00, tradeTime)
	if h, _ := s.Holdings(b.ID); len(h) != 0 {
		t.Fatal("user B can see user A's shares")
	}
	if _, err := s.MarketOrder(b.ID, "TD", Sell, 1, 60_00, tradeTime); err != ErrNotEnoughShares {
		t.Fatalf("user B sold user A's shares: %v", err)
	}
}

func TestLimitBuyReservesCashAndFillsAtBetterPrice(t *testing.T) {
	s := newTestDB(t)
	u, _ := s.CreateUser("a@example.com", "h")

	o, err := s.LimitOrder(u.ID, "SHOP", Buy, 100, 90_00, tradeTime) // buy 100 if it drops to $90
	if err != nil || o.Status != "open" {
		t.Fatalf("%+v %v", o, err)
	}
	if c, _ := s.Cash(u.ID); c != StartingCash-9_000_00 {
		t.Fatalf("cash = %v: $9,000 should be set aside", c)
	}
	if r, _ := s.Reserved(u.ID); r != 9_000_00 {
		t.Fatalf("reserved = %v, want $9,000", r)
	}
	// The reserved cash can't be spent again.
	if _, err := s.MarketOrder(u.ID, "AAPL", Buy, 1, 95_000_00, tradeTime); err != ErrNotEnoughCash {
		t.Fatalf("spent reserved cash: %v", err)
	}

	// Price is $95: too high, nothing happens.
	if n, _ := s.FillLimitOrders("SHOP", 95_00, tradeTime); n != 0 {
		t.Fatal("filled above the limit")
	}
	// Price drops to $88: fills at $88 (better than $90), $200 comes back.
	if n, _ := s.FillLimitOrders("SHOP", 88_00, tradeTime); n != 1 {
		t.Fatal("did not fill at the limit")
	}
	if c, _ := s.Cash(u.ID); c != StartingCash-8_800_00 {
		t.Fatalf("cash = %v, want $100,000 - $8,800", c)
	}
	h, _ := s.Holdings(u.ID)
	if len(h) != 1 || h[0].Quantity != 100 || h[0].AvgCost != 88_00 {
		t.Fatalf("holdings = %+v", h)
	}
	orders, _ := s.Orders(u.ID, 1)
	if orders[0].Status != "filled" || *orders[0].FillPrice != 88_00 || orders[0].FilledAt == nil {
		t.Fatalf("order = %+v", orders[0])
	}
	// Filling twice does nothing.
	if n, _ := s.FillLimitOrders("SHOP", 80_00, tradeTime); n != 0 {
		t.Fatal("filled the same order twice")
	}
}

func TestLimitSellReservesShares(t *testing.T) {
	s := newTestDB(t)
	u, _ := s.CreateUser("a@example.com", "h")
	s.MarketOrder(u.ID, "RY", Buy, 10, 120_00, tradeTime)

	if _, err := s.LimitOrder(u.ID, "RY", Sell, 8, 130_00, tradeTime); err != nil {
		t.Fatal(err)
	}
	// Only 2 shares are free now: the other 8 are promised.
	if _, err := s.MarketOrder(u.ID, "RY", Sell, 3, 125_00, tradeTime); err != ErrNotEnoughShares {
		t.Fatalf("sold promised shares: %v", err)
	}
	if _, err := s.LimitOrder(u.ID, "RY", Sell, 3, 140_00, tradeTime); err != ErrNotEnoughShares {
		t.Fatalf("promised the same shares twice: %v", err)
	}
	if n, _ := s.FillLimitOrders("RY", 131_00, tradeTime); n != 1 {
		t.Fatal("sell limit did not fill when the price rose")
	}
	h, _ := s.Holdings(u.ID)
	if h[0].Quantity != 2 {
		t.Fatalf("holdings = %+v, want 2 left", h)
	}
}

func TestCancelGivesCashBack(t *testing.T) {
	s := newTestDB(t)
	a, _ := s.CreateUser("a@example.com", "h")
	b, _ := s.CreateUser("b@example.com", "h")
	o, _ := s.LimitOrder(a.ID, "TD", Buy, 10, 50_00, tradeTime)

	if err := s.CancelOrder(b.ID, o.ID); err != ErrNotFound {
		t.Fatalf("user B cancelled user A's order: %v", err)
	}
	if err := s.CancelOrder(a.ID, o.ID); err != nil {
		t.Fatal(err)
	}
	if c, _ := s.Cash(a.ID); c != StartingCash {
		t.Fatalf("cash = %v after cancel, want it all back", c)
	}
	if err := s.CancelOrder(a.ID, o.ID); err != ErrNotFound {
		t.Fatalf("cancelled twice: %v", err)
	}
	if n, _ := s.FillLimitOrders("TD", 1_00, tradeTime); n != 0 {
		t.Fatal("a cancelled order filled")
	}
}

func TestOpenOrderSymbols(t *testing.T) {
	s := newTestDB(t)
	a, _ := s.CreateUser("a@example.com", "h")
	b, _ := s.CreateUser("b@example.com", "h")
	s.LimitOrder(a.ID, "TD", Buy, 1, 50_00, tradeTime)
	s.LimitOrder(b.ID, "AAPL", Buy, 1, 50_00, tradeTime)
	s.LimitOrder(b.ID, "TD", Buy, 1, 40_00, tradeTime)
	syms, _ := s.OpenOrderSymbols()
	if len(syms) != 2 || syms[0] != "AAPL" || syms[1] != "TD" {
		t.Fatalf("symbols = %v", syms)
	}
}

func TestSnapshots(t *testing.T) {
	s := newTestDB(t)
	a, _ := s.CreateUser("a@example.com", "h")
	b, _ := s.CreateUser("b@example.com", "h")
	s.MarketOrder(a.ID, "TD", Buy, 1, 60_00, tradeTime) // only A has traded

	if ids, _ := s.TraderIDs(); len(ids) != 1 || ids[0] != a.ID {
		t.Fatalf("traders = %v, want only user A", ids)
	}
	day := 24 * time.Hour
	s.SaveSnapshot(a.ID, tradeTime.Add(-3*day), 100_000_00)
	s.SaveSnapshot(a.ID, tradeTime.Add(-1*day), 101_000_00)
	s.SaveSnapshot(a.ID, tradeTime.Add(-1*day), 101_500_00) // same time again: replaces
	s.SaveSnapshot(b.ID, tradeTime, 5)

	got, _ := s.Snapshots(a.ID, tradeTime.Add(-2*day))
	if len(got) != 1 || got[0].Value != 101_500_00 || !got[0].At.Equal(tradeTime.Add(-day)) {
		t.Fatalf("snapshots = %+v", got)
	}
	if all, _ := s.Snapshots(a.ID, time.Time{}); len(all) != 2 {
		t.Fatalf("all snapshots = %+v", all)
	}
}
