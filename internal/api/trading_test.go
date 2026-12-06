package api

import (
	"context"
	"net/http"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/oshiya0404/northfold/internal/market"
	"github.com/oshiya0404/northfold/internal/rules"
	"github.com/oshiya0404/northfold/internal/store"
)

// fakeMarket: prices we set by hand, so the test knows the exact numbers.
type fakeMarket struct {
	mu    sync.Mutex
	price map[string][2]market.Cents // symbol -> {price now, yesterday's close}
}

func (f *fakeMarket) set(sym string, now, prev market.Cents) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.price[sym] = [2]market.Cents{now, prev}
}
func (f *fakeMarket) Name() string { return "fake" }
func (f *fakeMarket) Quote(_ context.Context, sym string) (market.Quote, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	p, ok := f.price[sym]
	if !ok {
		return market.Quote{}, market.ErrUnknownSymbol
	}
	return market.Quote{Symbol: sym, Price: p[0], PrevClose: p[1], Time: time.Now()}, nil
}
func (f *fakeMarket) Bars(context.Context, string, market.Range) ([]market.Bar, error) {
	return nil, nil
}
func (f *fakeMarket) Search(context.Context, string) ([]market.Asset, error) { return nil, nil }

func newTradingServer(t *testing.T) (*browser, *fakeMarket) {
	ts, srv := newTestServerWithHandle(t)
	f := &fakeMarket{price: map[string][2]market.Cents{}}
	srv.market, srv.hub = f, market.NewHub(f)
	b := newBrowser(t, ts)
	b.signup("a@example.com")
	return b, f
}

func TestMarketOrderAndPortfolio(t *testing.T) {
	b, prices := newTradingServer(t)
	prices.set("AAPL", 200_00, 195_00)

	var o map[string]any
	if code := b.call("POST", "/api/orders", `{"symbol":"aapl","side":"buy","type":"market","quantity":10}`, &o); code != http.StatusCreated {
		t.Fatalf("buy = %d %v", code, o)
	}
	if o["status"] != "filled" || o["fillPriceCents"] != float64(200_00) || o["symbol"] != "AAPL" {
		t.Fatalf("order = %v", o)
	}

	// The price rises to $230: 10 shares bought at $200 are up $300 (+15%).
	prices.set("AAPL", 230_00, 220_00)
	var p portfolio
	b.call("GET", "/api/portfolio", "", &p)
	if p.Cash != 98_000_00 || p.Invested != 2_300_00 || p.Total != 100_300_00 || p.Gain != 300_00 {
		t.Fatalf("portfolio = %+v", p)
	}
	pos := p.Positions[0]
	// Bought today, so "today" counts from the $200 we paid: also +$300.
	if pos.Gain != 300_00 || pos.GainPct != 15 || pos.DayChange != 300_00 || !pos.PriceIsLive {
		t.Fatalf("position = %+v (want +$300, +15%%, +$300 today)", pos)
	}
}

func TestOrderErrors(t *testing.T) {
	b, prices := newTradingServer(t)
	prices.set("TD", 60_00, 60_00)
	cases := []struct {
		body string
		want int
	}{
		{`{"symbol":"TD","side":"buy","type":"market","quantity":5000}`, http.StatusUnprocessableEntity}, // $300k > $100k
		{`{"symbol":"TD","side":"sell","type":"market","quantity":1}`, http.StatusUnprocessableEntity},   // own none
		{`{"symbol":"TD","side":"buy","type":"market","quantity":0}`, http.StatusBadRequest},
		{`{"symbol":"TD","side":"buy","type":"stop","quantity":1}`, http.StatusBadRequest},
		{`{"symbol":"TD","side":"buy","type":"limit","quantity":1}`, http.StatusBadRequest}, // no limit price
		{`{"symbol":"ZZZZ","side":"buy","type":"market","quantity":1}`, http.StatusNotFound},
		{`{"symbol":"TD","side":"buy","type":"market","quantity":1,"priceCents":1}`, http.StatusBadRequest}, // can't send your own price
	}
	for _, c := range cases {
		if code := b.call("POST", "/api/orders", c.body, nil); code != c.want {
			t.Errorf("%s = %d, want %d", c.body, code, c.want)
		}
	}
}

func TestLimitOrderWaitsThenCancels(t *testing.T) {
	b, prices := newTradingServer(t)
	prices.set("SHOP", 100_00, 100_00)

	var o map[string]any
	b.call("POST", "/api/orders", `{"symbol":"SHOP","side":"buy","type":"limit","quantity":10,"limitPriceCents":9000}`, &o)
	if o["status"] != "open" {
		t.Fatalf("limit below the price should wait: %v", o)
	}
	var p portfolio
	b.call("GET", "/api/portfolio", "", &p)
	if p.Reserved != 900_00 || p.Total != 100_000_00 {
		t.Fatalf("reserved cash still counts in the total: %+v", p)
	}

	id := int(o["id"].(float64))
	path := "/api/orders/" + strconv.Itoa(id)
	if code := b.call("DELETE", path, "", nil); code != http.StatusOK {
		t.Fatalf("cancel = %d", code)
	}
	if code := b.call("DELETE", path, "", nil); code != http.StatusNotFound {
		t.Fatalf("cancel twice = %d", code)
	}

	// Another user can't cancel or see my orders.
	other := newBrowser(t, b.ts)
	other.signup("b@example.com")
	var list []map[string]any
	other.call("GET", "/api/orders", "", &list)
	if len(list) != 0 {
		t.Fatalf("user B sees user A's orders: %v", list)
	}
}

func TestLimitOrderAlreadyPastTheLimitFillsNow(t *testing.T) {
	b, prices := newTradingServer(t)
	prices.set("RY", 120_00, 120_00)
	var o map[string]any
	// "Buy at $125 or less" when it's $120: fills immediately at $120.
	b.call("POST", "/api/orders", `{"symbol":"RY","side":"buy","type":"limit","quantity":2,"limitPriceCents":12500}`, &o)
	if o["status"] != "filled" || o["fillPriceCents"] != float64(120_00) {
		t.Fatalf("order = %v", o)
	}
}

func TestPortfolioHistory(t *testing.T) {
	ts, srv := newTestServerWithHandle(t)
	f := &fakeMarket{price: map[string][2]market.Cents{}}
	srv.market, srv.hub = f, market.NewHub(f)
	b := newBrowser(t, ts)
	b.signup("a@example.com")
	f.set("AAPL", 100_00, 100_00)
	b.call("POST", "/api/orders", `{"symbol":"AAPL","side":"buy","type":"market","quantity":100}`, nil)

	// Run the snapshot job at three moments while the price climbs.
	start := srv.now()
	for i, price := range []market.Cents{100_00, 110_00, 120_00} {
		f.set("AAPL", price, price)
		if err := srv.snapshotAll(context.Background(), start.Add(time.Duration(i)*time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	srv.now = func() time.Time { return start.Add(3 * time.Hour) }
	f.set("AAPL", 125_00, 125_00)

	var h history
	if code := b.call("GET", "/api/portfolio/history?range=1D", "", &h); code != http.StatusOK {
		t.Fatalf("history = %d", code)
	}
	// 3 saved points + the live value now: $100,000 -> $101,000 -> $102,000 -> $102,500.
	want := []rules.Cents{100_000_00, 101_000_00, 102_000_00, 102_500_00}
	if len(h.Points) != len(want) {
		t.Fatalf("points = %+v", h.Points)
	}
	for i, w := range want {
		if h.Points[i].Value != w {
			t.Errorf("point %d = %v, want %v", i, h.Points[i].Value, w)
		}
	}
	if h.Change != 2_500_00 || h.ChangePct != 2.5 {
		t.Fatalf("change = %v (%v%%), want +$2,500 (+2.5%%)", h.Change, h.ChangePct)
	}
	if code := b.call("GET", "/api/portfolio/history?range=5Y", "", nil); code != http.StatusBadRequest {
		t.Fatalf("bad range = %d", code)
	}
}

func TestHistoryStartsAtFirstTrade(t *testing.T) {
	ts, srv := newTestServerWithHandle(t)
	f := &fakeMarket{price: map[string][2]market.Cents{"TD": {60_00, 60_00}}}
	srv.market, srv.hub = f, market.NewHub(f)
	b := newBrowser(t, ts)
	b.signup("a@example.com")

	var h history
	b.call("GET", "/api/portfolio/history?range=1D", "", &h)
	if len(h.Points) != 1 {
		t.Fatalf("no trades yet: want just the live point, got %+v", h.Points)
	}

	b.call("POST", "/api/orders", `{"symbol":"TD","side":"buy","type":"market","quantity":100}`, nil)
	f.set("TD", 61_00, 60_00) // up $1 a share
	b.call("GET", "/api/portfolio/history?range=1D", "", &h)
	if len(h.Points) != 2 || h.Points[0].Value != store.StartingCash || h.Change != 100_00 {
		t.Fatalf("history = %+v, want $100,000 then +$100", h)
	}
}

func TestTodaysChangeCountsFromBuyPrice(t *testing.T) {
	b, prices := newTradingServer(t)
	prices.set("SPY", 500_00, 490_00) // yesterday closed at $490, now $500
	b.call("POST", "/api/orders", `{"symbol":"SPY","side":"buy","type":"market","quantity":10}`, nil)

	var p portfolio
	b.call("GET", "/api/portfolio", "", &p)
	if p.Positions[0].DayChange != 0 {
		t.Fatalf("just bought at $500 and it's still $500: today = %v, want $0", p.Positions[0].DayChange)
	}
	prices.set("SPY", 503_00, 490_00)
	b.call("GET", "/api/portfolio", "", &p)
	if p.Positions[0].DayChange != 30_00 {
		t.Fatalf("today = %v, want +$30 (10 shares × $3 since buying)", p.Positions[0].DayChange)
	}
}

// 50 buy requests arrive at the same moment (a double-clicking user, a
// retrying phone, or a script). Each costs $3,000 and there's $100,000:
// exactly 33 can succeed, and the account must end at exactly $1,000.
func TestConcurrentBuysCannotOverspend(t *testing.T) {
	b, prices := newTradingServer(t)
	prices.set("AAPL", 300_00, 300_00)

	var wg sync.WaitGroup
	var mu sync.Mutex
	codes := map[int]int{}
	for range 50 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			code := b.call("POST", "/api/orders", `{"symbol":"AAPL","side":"buy","type":"market","quantity":10}`, nil)
			mu.Lock()
			codes[code]++
			mu.Unlock()
		}()
	}
	wg.Wait()

	if codes[http.StatusCreated] != 33 || codes[http.StatusUnprocessableEntity] != 17 {
		t.Fatalf("responses = %v, want 33 × 201 and 17 × 422", codes)
	}
	var p portfolio
	b.call("GET", "/api/portfolio", "", &p)
	if p.Cash != 1_000_00 || p.Positions[0].Quantity != 330 {
		t.Fatalf("cash %v, shares %d: want $1,000 left and 330 shares", p.Cash, p.Positions[0].Quantity)
	}
}

func TestLedgerEndpointAndRealizedSplit(t *testing.T) {
	b, prices := newTradingServer(t)
	prices.set("SHOP", 100_00, 100_00)
	b.call("POST", "/api/orders", `{"symbol":"SHOP","side":"buy","type":"market","quantity":10}`, nil)
	prices.set("SHOP", 120_00, 100_00)
	b.call("POST", "/api/orders", `{"symbol":"SHOP","side":"sell","type":"market","quantity":4}`, nil)
	prices.set("SHOP", 130_00, 100_00)

	// Sold 4 at +$20 each = $80 realized; 6 still held at +$30 each = $180 on paper.
	var p portfolio
	b.call("GET", "/api/portfolio", "", &p)
	if p.Realized != 80_00 || p.Unrealized != 180_00 || p.Gain != p.Realized+p.Unrealized {
		t.Fatalf("realized %v unrealized %v total %v, want +$80 + $180 = $260", p.Realized, p.Unrealized, p.Gain)
	}

	var l struct {
		Reconciled bool                   `json:"reconciled"`
		Balances   map[string]rules.Cents `json:"balances"`
		Entries    []store.LedgerEntry    `json:"entries"`
	}
	if code := b.call("GET", "/api/ledger", "", &l); code != http.StatusOK {
		t.Fatalf("ledger = %d", code)
	}
	if !l.Reconciled || len(l.Entries) != 3 || l.Balances["securities:SHOP"] != 600_00 {
		t.Fatalf("ledger = %+v", l)
	}

	// Another user sees only their own (empty) books.
	other := newBrowser(t, b.ts)
	other.signup("b@example.com")
	other.call("GET", "/api/ledger", "", &l)
	if len(l.Entries) != 0 {
		t.Fatalf("user B sees user A's ledger: %+v", l.Entries)
	}
}
