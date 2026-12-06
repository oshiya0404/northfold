package market

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// Alpaca gets real US stock data from Alpaca's market-data API.
// The free plan streams real-time prices from the IEX exchange and has years
// of price history for charts. Keys come from environment variables; they
// are never written in the code.
type Alpaca struct {
	KeyID, Secret string
	DataURL       string // https://data.alpaca.markets
	TradingURL    string // https://paper-api.alpaca.markets (asset list for search)
	Feed          string // "iex" on the free plan
	HTTP          *http.Client

	mu        sync.Mutex
	assets    []Asset   // every tradable US stock, cached for search
	assetsAt  time.Time // when the cache was filled
	assetsTTL time.Duration
}

func NewAlpaca(keyID, secret string) *Alpaca {
	return &Alpaca{
		KeyID: keyID, Secret: secret,
		DataURL:    "https://data.alpaca.markets",
		TradingURL: "https://paper-api.alpaca.markets",
		Feed:       "iex",
		HTTP:       &http.Client{Timeout: 10 * time.Second}, // never wait forever on the network
		assetsTTL:  24 * time.Hour,
	}
}

func (a *Alpaca) Name() string { return "alpaca-" + a.Feed }

// get calls an Alpaca endpoint and decodes the JSON answer into out.
func (a *Alpaca) get(ctx context.Context, base, path string, q url.Values, out any) error {
	u := base + path
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	req.Header.Set("APCA-API-KEY-ID", a.KeyID)
	req.Header.Set("APCA-API-SECRET-KEY", a.Secret)
	res, err := a.HTTP.Do(req)
	if err != nil {
		return fmt.Errorf("alpaca: %w", err)
	}
	defer res.Body.Close()
	switch {
	case res.StatusCode == http.StatusUnauthorized || res.StatusCode == http.StatusForbidden:
		return errors.New("alpaca: keys rejected; check ALPACA_KEY_ID and ALPACA_SECRET_KEY")
	case res.StatusCode == http.StatusNotFound || res.StatusCode == http.StatusUnprocessableEntity:
		return ErrUnknownSymbol
	case res.StatusCode == http.StatusTooManyRequests:
		return errors.New("alpaca: rate limit reached; try again in a minute")
	case res.StatusCode != http.StatusOK:
		return fmt.Errorf("alpaca: unexpected status %d", res.StatusCode)
	}
	return json.NewDecoder(res.Body).Decode(out)
}

// Alpaca sends prices as dollars with decimals; Northfold stores cents.
func dollarsToCents(d float64) Cents { return Cents(math.Round(d * 100)) }

type alpacaBar struct {
	T time.Time `json:"t"`
	O float64   `json:"o"`
	H float64   `json:"h"`
	L float64   `json:"l"`
	C float64   `json:"c"`
	V int64     `json:"v"`
}

func (b alpacaBar) toBar() Bar {
	return Bar{Time: b.T, Open: dollarsToCents(b.O), High: dollarsToCents(b.H),
		Low: dollarsToCents(b.L), Close: dollarsToCents(b.C), Volume: b.V}
}

// IsCanadian reports whether a ticker is listed in Canada: ".TO" is the
// Toronto Stock Exchange, ".V" the TSX Venture, ".NE" Cboe Canada, ".CN" the CSE.
// (US class shares like "BRK.B" are still US.)
func IsCanadian(symbol string) bool {
	for _, suffix := range []string{".TO", ".V", ".NE", ".CN"} {
		if strings.HasSuffix(symbol, suffix) {
			return true
		}
	}
	return false
}

// Alpaca only has US listings; Canadian tickers go to another provider.
func isUS(symbol string) bool { return !IsCanadian(symbol) }

// Quote uses the "snapshot" endpoint: latest trade plus yesterday's bar in one call.
func (a *Alpaca) Quote(ctx context.Context, symbol string) (Quote, error) {
	if !isUS(symbol) {
		return Quote{}, ErrUnknownSymbol
	}
	var snap struct {
		LatestTrade *struct {
			T time.Time `json:"t"`
			P float64   `json:"p"`
		} `json:"latestTrade"`
		DailyBar     *alpacaBar `json:"dailyBar"`
		PrevDailyBar *alpacaBar `json:"prevDailyBar"`
	}
	path := "/v2/stocks/" + url.PathEscape(symbol) + "/snapshot"
	if err := a.get(ctx, a.DataURL, path, url.Values{"feed": {a.Feed}}, &snap); err != nil {
		return Quote{}, err
	}
	if snap.LatestTrade == nil || snap.LatestTrade.P <= 0 {
		return Quote{}, ErrUnknownSymbol
	}
	q := Quote{Symbol: symbol, Price: dollarsToCents(snap.LatestTrade.P), Time: snap.LatestTrade.T, Source: a.Name()}
	if snap.PrevDailyBar != nil {
		q.PrevClose = dollarsToCents(snap.PrevDailyBar.C)
	}
	return q, nil
}

// Alpaca's names for our bar sizes.
var alpacaTimeframes = map[time.Duration]string{
	5 * time.Minute: "5Min", 30 * time.Minute: "30Min", 2 * time.Hour: "2Hour", 24 * time.Hour: "1Day",
}

func (a *Alpaca) Bars(ctx context.Context, symbol string, r Range) ([]Bar, error) {
	if !isUS(symbol) {
		return nil, ErrUnknownSymbol
	}
	lookback, size, err := r.Window()
	if err != nil {
		return nil, err
	}
	end := time.Now().UTC()
	q := url.Values{
		"timeframe":  {alpacaTimeframes[size]},
		"start":      {end.Add(-lookback).Format(time.RFC3339)},
		"end":        {end.Format(time.RFC3339)},
		"feed":       {a.Feed},
		"adjustment": {"all"}, // adjust old prices for stock splits, so charts don't show fake crashes
		"limit":      {"10000"},
	}
	path := "/v2/stocks/" + url.PathEscape(symbol) + "/bars"
	var bars []Bar
	for page := 0; page < 5; page++ { // results come in pages; follow next_page_token
		var res struct {
			Bars          []alpacaBar `json:"bars"`
			NextPageToken *string     `json:"next_page_token"`
		}
		if err := a.get(ctx, a.DataURL, path, q, &res); err != nil {
			return nil, err
		}
		for _, b := range res.Bars {
			bars = append(bars, b.toBar())
		}
		if res.NextPageToken == nil || *res.NextPageToken == "" {
			break
		}
		q.Set("page_token", *res.NextPageToken)
	}
	if bars == nil {
		bars = []Bar{}
	}
	return bars, nil
}

// Search looks through Alpaca's list of tradable US stocks. The list (~10,000
// assets) is downloaded once and cached for a day instead of on every keystroke.
func (a *Alpaca) Search(ctx context.Context, query string) ([]Asset, error) {
	q := strings.ToUpper(strings.TrimSpace(query))
	if q == "" {
		return []Asset{}, nil
	}
	assets, err := a.assetList(ctx)
	if err != nil {
		return nil, err
	}
	var exact, prefix, name []Asset
	for _, as := range assets {
		switch {
		case as.Symbol == q:
			exact = append(exact, as)
		case strings.HasPrefix(as.Symbol, q):
			prefix = append(prefix, as)
		case len(q) >= 3 && strings.Contains(strings.ToUpper(as.Name), q):
			name = append(name, as)
		}
	}
	out := append(append(exact, prefix...), name...)
	if len(out) > 10 {
		out = out[:10]
	}
	if out == nil {
		out = []Asset{}
	}
	return out, nil
}

func (a *Alpaca) assetList(ctx context.Context) ([]Asset, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.assets != nil && time.Since(a.assetsAt) < a.assetsTTL {
		return a.assets, nil
	}
	var raw []struct {
		Symbol   string `json:"symbol"`
		Name     string `json:"name"`
		Exchange string `json:"exchange"`
		Tradable bool   `json:"tradable"`
	}
	q := url.Values{"status": {"active"}, "asset_class": {"us_equity"}}
	if err := a.get(ctx, a.TradingURL, "/v2/assets", q, &raw); err != nil {
		return nil, err
	}
	list := make([]Asset, 0, len(raw))
	for _, r := range raw {
		if r.Tradable {
			list = append(list, Asset{Symbol: r.Symbol, Name: r.Name, Exchange: r.Exchange})
		}
	}
	a.assets, a.assetsAt = list, time.Now()
	return list, nil
}
