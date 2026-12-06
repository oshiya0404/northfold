// Package market gets stock prices. The rest of the app only talks to the
// Provider interface below, so the data source (a real feed, or the built-in
// simulator for development and tests) can be swapped without touching
// anything else.
package market

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
)

// Prices are in cents, like all money in Northfold.
type Cents = int64

// Quote is the latest price of one stock.
type Quote struct {
	Symbol    string    `json:"symbol"`
	Price     Cents     `json:"priceCents"`
	PrevClose Cents     `json:"prevCloseCents"` // yesterday's closing price, for "+1.2% today"
	Time      time.Time `json:"time"`
	Delayed   bool      `json:"delayed"` // true if the source is not real-time
	Source    string    `json:"source"`  // e.g. "alpaca-iex", "simulated"
}

// Change is how much the price moved since yesterday's close.
func (q Quote) Change() Cents { return q.Price - q.PrevClose }

// ChangePct is that move as a percentage (1.25 means +1.25%).
func (q Quote) ChangePct() float64 {
	if q.PrevClose == 0 {
		return 0
	}
	return float64(q.Change()) / float64(q.PrevClose) * 100
}

// Bar is one candle on a price chart: open, high, low, close over a period.
type Bar struct {
	Time   time.Time `json:"time"`
	Open   Cents     `json:"open"`
	High   Cents     `json:"high"`
	Low    Cents     `json:"low"`
	Close  Cents     `json:"close"`
	Volume int64     `json:"volume"`
}

// Range is a chart's time window, like the 1D / 1W / 1M / 1Y buttons in an app.
type Range string

const (
	Day   Range = "1D"
	Week  Range = "1W"
	Month Range = "1M"
	Year  Range = "1Y"
)

// Window returns how far back a range goes and how wide each bar is.
// 1D uses 5-minute bars, 1Y uses daily bars: about 50-300 points per chart.
func (r Range) Window() (lookback, barSize time.Duration, err error) {
	switch r {
	case Day:
		return 24 * time.Hour, 5 * time.Minute, nil
	case Week:
		return 7 * 24 * time.Hour, 30 * time.Minute, nil
	case Month:
		return 31 * 24 * time.Hour, 2 * time.Hour, nil
	case Year:
		return 366 * 24 * time.Hour, 24 * time.Hour, nil
	}
	return 0, 0, fmt.Errorf("range must be 1D, 1W, 1M or 1Y")
}

// Asset is a stock or ETF you can search for and trade.
type Asset struct {
	Symbol   string `json:"symbol"`
	Name     string `json:"name"`
	Exchange string `json:"exchange"`
}

// Provider is anything that can supply market data.
type Provider interface {
	Quote(ctx context.Context, symbol string) (Quote, error)
	Bars(ctx context.Context, symbol string, r Range) ([]Bar, error)
	Search(ctx context.Context, query string) ([]Asset, error)
	Name() string
}

var ErrUnknownSymbol = errors.New("unknown symbol")

// Tickers are letters, then optionally ".TO"-style suffixes or class shares
// like "BRK.B". Checking the format first keeps junk out of URLs and the database.
var symbolPattern = regexp.MustCompile(`^[A-Z]{1,6}(\.[A-Z]{1,3})?$`)

// NormalizeSymbol uppercases and validates a ticker like " shop.to " -> "SHOP.TO".
func NormalizeSymbol(s string) (string, error) {
	s = strings.ToUpper(strings.TrimSpace(s))
	if !symbolPattern.MatchString(s) {
		return "", fmt.Errorf("%q is not a valid ticker", s)
	}
	return s, nil
}
