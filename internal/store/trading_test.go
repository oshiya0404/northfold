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
