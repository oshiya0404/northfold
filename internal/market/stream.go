package market

import (
	"context"
	"log"
	"sort"
	"sync"
	"time"
)

// Hub keeps prices flowing to everyone who is watching.
//
// Instead of every open browser tab asking the data provider for prices
// (which would quickly hit its rate limit), ONE background loop fetches each
// watched symbol and fans the new quote out to every subscriber who wants it.
// This is the "publish/subscribe" (pub/sub) pattern.
type Hub struct {
	provider Provider
	// Budget: at most this many provider calls per minute (Alpaca's free
	// plan allows 200; we stay well under it).
	callsPerMinute int
	minInterval    time.Duration

	mu   sync.Mutex
	subs map[*Subscription]struct{}
	last map[string]Quote // most recent quote per symbol

	wake chan struct{} // nudges Run to fetch now when someone new subscribes
}

// Subscription is one viewer (e.g. one browser tab) and the symbols it watches.
type Subscription struct {
	symbols map[string]bool
	C       chan Quote // new quotes arrive here
}

func NewHub(p Provider) *Hub {
	return &Hub{
		provider:       p,
		callsPerMinute: 150,
		minInterval:    3 * time.Second,
		subs:           map[*Subscription]struct{}{},
		last:           map[string]Quote{},
		wake:           make(chan struct{}, 1),
	}
}

// Subscribe starts watching symbols. Prices already known are sent right
// away, so the page fills in instantly instead of waiting for the next poll.
func (h *Hub) Subscribe(symbols []string) *Subscription {
	s := &Subscription{symbols: map[string]bool{}, C: make(chan Quote, 64)}
	for _, sym := range symbols {
		s.symbols[sym] = true
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.subs[s] = struct{}{}
	for sym := range s.symbols {
		if q, ok := h.last[sym]; ok {
			select { // never block while holding the lock
			case s.C <- q:
			default:
			}
		}
	}
	// Wake the loop so a new page gets prices now, not after the next wait.
	select {
	case h.wake <- struct{}{}:
	default: // a wake-up is already pending
	}
	return s
}

// Unsubscribe stops a viewer (for example when the tab is closed).
func (h *Hub) Unsubscribe(s *Subscription) {
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.subs, s)
}

// watched returns every symbol someone is watching, without duplicates.
func (h *Hub) watched() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	set := map[string]bool{}
	for s := range h.subs {
		for sym := range s.symbols {
			set[sym] = true
		}
	}
	out := make([]string, 0, len(set))
	for sym := range set {
		out = append(out, sym)
	}
	sort.Strings(out)
	return out
}

// interval spreads calls out so n symbols never exceed the per-minute budget.
// 10 symbols -> every 4s; 30 symbols -> every 12s.
func (h *Hub) interval(n int) time.Duration {
	d := time.Duration(n) * time.Minute / time.Duration(h.callsPerMinute)
	if d < h.minInterval {
		d = h.minInterval
	}
	return d
}

// publish stores a quote and sends it to every subscriber watching that symbol.
// A slow viewer whose channel is full is skipped for this update rather than
// slowing everyone down; they'll get the next one.
func (h *Hub) publish(q Quote) {
	h.mu.Lock()
	defer h.mu.Unlock()
	prev, seen := h.last[q.Symbol]
	h.last[q.Symbol] = q
	if seen && prev.Price == q.Price && prev.PrevClose == q.PrevClose {
		return // nothing changed: don't send duplicates
	}
	for s := range h.subs {
		if s.symbols[q.Symbol] {
			select {
			case s.C <- q:
			default:
			}
		}
	}
}

// Last returns the most recent quote the hub has for a symbol.
func (h *Hub) Last(symbol string) (Quote, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	q, ok := h.last[symbol]
	return q, ok
}

// fetch gets quotes for symbols and publishes them. It returns false if ctx ended.
func (h *Hub) fetch(ctx context.Context, symbols []string) bool {
	for _, sym := range symbols {
		q, err := h.provider.Quote(ctx, sym)
		if err != nil {
			if ctx.Err() != nil {
				return false
			}
			log.Printf("price stream: %s: %v", sym, err)
			continue
		}
		h.publish(q)
	}
	return true
}

// missing returns watched symbols the hub has no price for yet.
func (h *Hub) missing() []string {
	var out []string
	for _, sym := range h.watched() {
		if _, ok := h.Last(sym); !ok {
			out = append(out, sym)
		}
	}
	return out
}

// Run polls until ctx is cancelled (when the server shuts down).
func (h *Hub) Run(ctx context.Context) {
	for {
		symbols := h.watched()
		if !h.fetch(ctx, symbols) {
			return
		}
		next := time.After(h.interval(len(symbols)))
	wait:
		for {
			select {
			case <-ctx.Done():
				return
			case <-h.wake:
				// Someone new is watching: fetch ONLY stocks we have no price
				// for yet, so opening many tabs can't break the rate budget.
				if !h.fetch(ctx, h.missing()) {
					return
				}
			case <-next:
				break wait
			}
		}
	}
}
