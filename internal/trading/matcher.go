// Package trading runs the background job that fills limit orders.
package trading

import (
	"context"
	"log"
	"slices"
	"time"

	"github.com/oshiya0404/northfold/internal/market"
	"github.com/oshiya0404/northfold/internal/rules"
	"github.com/oshiya0404/northfold/internal/store"
)

// MaxQuoteAge: older prices are ignored. When the market is closed the
// "latest" price can be from Friday; real brokers wait for the market to
// open instead of filling at an old price, and so do we.
const MaxQuoteAge = 15 * time.Minute

// Matcher watches live prices for every stock that has a waiting order
// and fills the orders whose limit is reached.
type Matcher struct {
	DB    *store.DB
	Hub   *market.Hub
	Now   func() time.Time
	Every time.Duration // how often to re-check which stocks to watch
}

// Run loops until ctx is cancelled (when the server shuts down).
//
// It subscribes to the same price hub the web pages use, so watching a
// stock here doesn't cost any extra calls to the data provider.
func (m *Matcher) Run(ctx context.Context) {
	var sub *market.Subscription
	var watching []string
	tick := time.NewTicker(m.Every)
	defer tick.Stop()
	defer func() {
		if sub != nil {
			m.Hub.Unsubscribe(sub)
		}
	}()

	for {
		// Which stocks have waiting orders right now? If that changed,
		// swap our subscription for one with the new list.
		symbols, err := m.DB.OpenOrderSymbols()
		if err != nil {
			log.Printf("matcher: %v", err)
		} else if !slices.Equal(symbols, watching) {
			if sub != nil {
				m.Hub.Unsubscribe(sub)
				sub = nil
			}
			if len(symbols) > 0 {
				sub = m.Hub.Subscribe(symbols)
			}
			watching = symbols
		}
		// Also check the last known prices: catches orders placed when
		// the price is already past the limit.
		for _, sym := range watching {
			if q, ok := m.Hub.Last(sym); ok {
				m.match(q)
			}
		}

		var updates chan market.Quote // nil channel = never ready, when not subscribed
		if sub != nil {
			updates = sub.C
		}
		select {
		case <-ctx.Done():
			return
		case q := <-updates:
			m.match(q)
		case <-tick.C:
		}
	}
}

func (m *Matcher) match(q market.Quote) {
	if m.Now().Sub(q.Time) > MaxQuoteAge {
		return // market closed or stale price: wait
	}
	n, err := m.DB.FillLimitOrders(q.Symbol, rules.Cents(q.Price), m.Now())
	if err != nil {
		log.Printf("matcher: filling %s: %v", q.Symbol, err)
	} else if n > 0 {
		log.Printf("matcher: filled %d %s order(s) at %d cents", n, q.Symbol, q.Price)
	}
}
