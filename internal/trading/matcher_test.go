package trading

import (
	"context"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/oshiya0404/northfold/internal/db"
	"github.com/oshiya0404/northfold/internal/market"
	"github.com/oshiya0404/northfold/internal/store"
)

// A fake price source we control: no internet, no randomness. The mutex
// is needed because the test changes prices while the hub reads them.
type fakePrices struct {
	mu    sync.Mutex
	price map[string]market.Cents
}

func (f *fakePrices) set(s string, p market.Cents) { f.mu.Lock(); f.price[s] = p; f.mu.Unlock() }

func (f *fakePrices) Name() string { return "fake" }
func (f *fakePrices) Quote(_ context.Context, s string) (market.Quote, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return market.Quote{Symbol: s, Price: f.price[s], PrevClose: f.price[s], Time: time.Now()}, nil
}
func (f *fakePrices) Bars(context.Context, string, market.Range) ([]market.Bar, error) {
	return nil, nil
}
func (f *fakePrices) Search(context.Context, string) ([]market.Asset, error) { return nil, nil }

func TestMatcherFillsWhenPriceIsReached(t *testing.T) {
	conn, err := db.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	st := store.NewDB(conn)
	u, _ := st.CreateUser("a@example.com", "h")

	prices := &fakePrices{price: map[string]market.Cents{"AAPL": 200_00}}
	hub := market.NewHub(prices)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go hub.Run(ctx)
	m := &Matcher{DB: st, Hub: hub, Now: time.Now, Every: 20 * time.Millisecond}
	go m.Run(ctx)

	// Limit buy at $190 while the price is $200: it must wait.
	if _, err := st.LimitOrder(u.ID, "AAPL", store.Buy, 5, 190_00, time.Now()); err != nil {
		t.Fatal(err)
	}
	time.Sleep(150 * time.Millisecond)
	if o, _ := st.Orders(u.ID, 1); o[0].Status != "open" {
		t.Fatalf("filled above the limit: %+v", o[0])
	}

	// The price drops: the matcher should fill it on its own.
	prices.set("AAPL", 185_00)
	waitFor(t, func() bool {
		o, _ := st.Orders(u.ID, 1)
		return o[0].Status == "filled"
	})
	if h, _ := st.Holdings(u.ID); len(h) != 1 || h[0].Quantity != 5 {
		t.Fatalf("holdings = %+v", h)
	}
}

func TestMatcherIgnoresOldPrices(t *testing.T) {
	conn, _ := db.Open(filepath.Join(t.TempDir(), "t.db"))
	defer conn.Close()
	st := store.NewDB(conn)
	u, _ := st.CreateUser("a@example.com", "h")
	st.LimitOrder(u.ID, "TD", store.Buy, 1, 60_00, time.Now())

	m := &Matcher{DB: st, Now: time.Now}
	m.match(market.Quote{Symbol: "TD", Price: 50_00, Time: time.Now().Add(-2 * 24 * time.Hour)}) // Friday's price
	if o, _ := st.Orders(u.ID, 1); o[0].Status != "open" {
		t.Fatal("filled at a two-day-old price")
	}
	m.match(market.Quote{Symbol: "TD", Price: 50_00, Time: time.Now()})
	if o, _ := st.Orders(u.ID, 1); o[0].Status != "filled" {
		t.Fatal("did not fill at a fresh price")
	}
}

func waitFor(t *testing.T, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatal("timed out waiting")
}
