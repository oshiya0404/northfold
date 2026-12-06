package market

import (
	"context"
	"hash/fnv"
	"math"
	"sort"
	"strings"
	"time"
)

// Simulated is a fake market for development and tests: no API key, no
// internet. Prices move realistically and are DETERMINISTIC: the price of a
// symbol at a given minute is always the same, so the latest quote and the
// chart always agree, and tests get repeatable numbers.
type Simulated struct {
	Now func() time.Time // swappable "current time" for tests
}

func NewSimulated() *Simulated { return &Simulated{Now: time.Now} }

func (s *Simulated) Name() string { return "simulated" }

type simAsset struct {
	Asset
	base float64 // typical price in dollars
}

// Big US names, Canadian companies through their US listings, and ETFs
// that track the major indexes (SPY = S&P 500, QQQ = NASDAQ-100, DIA = Dow,
// EWC = Canadian market). Same symbols as live mode, so nothing changes
// when real keys are added.
var simAssets = []simAsset{
	{Asset{"AAPL", "Apple Inc.", "NASDAQ"}, 230},
	{Asset{"MSFT", "Microsoft Corporation", "NASDAQ"}, 440},
	{Asset{"NVDA", "NVIDIA Corporation", "NASDAQ"}, 140},
	{Asset{"GOOGL", "Alphabet Inc. Class A", "NASDAQ"}, 175},
	{Asset{"AMZN", "Amazon.com, Inc.", "NASDAQ"}, 200},
	{Asset{"TSLA", "Tesla, Inc.", "NASDAQ"}, 250},
	{Asset{"SPY", "SPDR S&P 500 ETF (tracks the S&P 500)", "NYSE Arca"}, 590},
	{Asset{"QQQ", "Invesco QQQ (tracks the NASDAQ-100)", "NASDAQ"}, 510},
	{Asset{"DIA", "SPDR Dow Jones ETF (tracks the Dow)", "NYSE Arca"}, 430},
	{Asset{"EWC", "iShares MSCI Canada ETF (tracks Canadian stocks)", "NYSE Arca"}, 42},
	{Asset{"SHOP", "Shopify Inc.", "NASDAQ"}, 110},
	{Asset{"RY", "Royal Bank of Canada", "NYSE"}, 125},
	{Asset{"TD", "Toronto-Dominion Bank", "NYSE"}, 60},
	{Asset{"ENB", "Enbridge Inc.", "NYSE"}, 43},
	{Asset{"CNI", "Canadian National Railway", "NYSE"}, 105},
}

func findSim(symbol string) (simAsset, bool) {
	for _, a := range simAssets {
		if a.Symbol == symbol {
			return a, true
		}
	}
	return simAsset{}, false
}

// unit turns (symbol, n) into a repeatable pseudo-random number in [-1, 1].
func unit(symbol string, n int64) float64 {
	h := fnv.New64a()
	h.Write([]byte(symbol))
	var b [8]byte
	for i := range b {
		b[i] = byte(n >> (8 * i))
	}
	h.Write(b[:])
	return float64(h.Sum64()%2_000_001)/1_000_000 - 1
}

// Octaves of the random walk, in minutes: 1 min, 4 min, 16 min ... ~6 months.
// Each one adds random bumps at its own time scale.
var octaves = []int64{1, 4, 16, 64, 256, 1024, 4096, 16384, 65536, 262144}

// priceAt is the simulated price (in dollars) at time t.
//
// Real prices look like a "random walk": jagged at every zoom level, with
// no repeating pattern. We fake one without storing any history: for each
// octave we pick a repeatable random number at evenly spaced points and
// draw straight lines between them, then add all octaves together. Bigger
// time scales get bigger bumps (by the square root of the scale, which is
// how real random walks grow). Same symbol + same minute = same price.
func priceAt(a simAsset, t time.Time) float64 {
	min := t.Unix() / 60
	vol := 0.7 + 0.35*(unit(a.Symbol, -3)+1) // each stock is calmer or wilder
	sum := 0.0
	for k, size := range octaves {
		i, frac := min/size, float64(min%size)/float64(size)
		key := a.Symbol + string(rune('a'+k))
		left, right := unit(key, i), unit(key, i+1)
		sum += (left + (right-left)*frac) * 0.0004 * math.Sqrt(float64(size))
	}
	return a.base * math.Exp(vol*sum)
}

func toCents(dollars float64) Cents { return Cents(math.Round(dollars * 100)) }

// prevClose is the price at the last 4 pm New York close before t.
func prevClose(a simAsset, t time.Time) Cents {
	ny, err := time.LoadLocation("America/New_York")
	if err != nil {
		ny = time.FixedZone("ET", -5*3600)
	}
	local := t.In(ny)
	close := time.Date(local.Year(), local.Month(), local.Day(), 16, 0, 0, 0, ny)
	if !close.Before(t) {
		close = close.AddDate(0, 0, -1)
	}
	return toCents(priceAt(a, close))
}

func (s *Simulated) Quote(ctx context.Context, symbol string) (Quote, error) {
	a, ok := findSim(symbol)
	if !ok {
		return Quote{}, ErrUnknownSymbol
	}
	now := s.Now().Truncate(time.Minute)
	return Quote{
		Symbol: symbol, Price: toCents(priceAt(a, now)), PrevClose: prevClose(a, now),
		Time: now, Source: s.Name(),
	}, nil
}

func (s *Simulated) Bars(ctx context.Context, symbol string, r Range) ([]Bar, error) {
	a, ok := findSim(symbol)
	if !ok {
		return nil, ErrUnknownSymbol
	}
	lookback, size, err := r.Window()
	if err != nil {
		return nil, err
	}
	end := s.Now().Truncate(size)
	start := end.Add(-lookback)
	step := size / 12 // sample 12 points inside each bar for its high and low
	if step < time.Minute {
		step = time.Minute
	}
	var bars []Bar
	for t := start; t.Before(end); t = t.Add(size) {
		b := Bar{Time: t, Open: toCents(priceAt(a, t)), High: math.MinInt64, Low: math.MaxInt64}
		for u := t; !u.After(t.Add(size)); u = u.Add(step) {
			p := toCents(priceAt(a, u))
			b.High, b.Low = max(b.High, p), min(b.Low, p)
		}
		b.Close = toCents(priceAt(a, t.Add(size)))
		b.High, b.Low = max(b.High, b.Open, b.Close), min(b.Low, b.Open, b.Close)
		// Busier bars when the price moves more, like real trading.
		move := math.Abs(float64(b.High-b.Low)) / float64(b.Open) * 1000
		b.Volume = int64((20_000 + (unit(a.Symbol, t.Unix())+1)*30_000) * (1 + move))
		bars = append(bars, b)
	}
	return bars, nil
}

func (s *Simulated) Search(ctx context.Context, query string) ([]Asset, error) {
	q := strings.ToUpper(strings.TrimSpace(query))
	if q == "" {
		return []Asset{}, nil
	}
	out := []Asset{}
	for _, a := range simAssets {
		if strings.HasPrefix(a.Symbol, q) || strings.Contains(strings.ToUpper(a.Name), q) {
			out = append(out, a.Asset)
		}
	}
	// Best matches first: exact ticker, then tickers starting with the
	// query, then names containing it; alphabetical within each group.
	rank := func(a Asset) int {
		switch {
		case a.Symbol == q:
			return 0
		case strings.HasPrefix(a.Symbol, q):
			return 1
		}
		return 2
	}
	sort.SliceStable(out, func(i, j int) bool {
		if ri, rj := rank(out[i]), rank(out[j]); ri != rj {
			return ri < rj
		}
		return out[i].Symbol < out[j].Symbol
	})
	if len(out) > 10 {
		out = out[:10]
	}
	return out, nil
}
