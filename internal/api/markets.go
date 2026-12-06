package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/oshiya0404/northfold/internal/market"
	"github.com/oshiya0404/northfold/internal/store"
)

// quoteJSON is what the browser receives: the quote plus "today's change",
// worked out on the server so every page shows the same numbers.
type quoteJSON struct {
	market.Quote
	ChangeCents int64   `json:"changeCents"`
	ChangePct   float64 `json:"changePct"`
}

func toJSON(q market.Quote) quoteJSON {
	return quoteJSON{Quote: q, ChangeCents: q.Change(), ChangePct: q.ChangePct()}
}

// marketErr turns provider errors into the right HTTP answer.
func marketErr(w http.ResponseWriter, err error) {
	var ce *market.CanadianError
	switch {
	case errors.As(err, &ce):
		writeErr(w, http.StatusNotFound, err)
	case errors.Is(err, market.ErrUnknownSymbol):
		writeErr(w, http.StatusNotFound, errors.New("no stock with that ticker"))
	case errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled):
		writeErr(w, http.StatusGatewayTimeout, errors.New("market data took too long; try again"))
	default:
		log.Printf("market data: %v", err)
		// 502 = "the service we depend on failed", not our own bug.
		writeErr(w, http.StatusBadGateway, errors.New("market data is unavailable right now"))
	}
}

func symbolFrom(w http.ResponseWriter, raw string) (string, bool) {
	sym, err := market.NormalizeSymbol(raw)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return "", false
	}
	return sym, true
}

// quote: GET /api/market/quote/AAPL
// If the live hub fetched this symbol in the last 15 seconds, reuse that
// instead of spending another call on the data provider.
func (s *Server) quote(w http.ResponseWriter, r *http.Request, u store.User) {
	sym, ok := symbolFrom(w, r.PathValue("symbol"))
	if !ok {
		return
	}
	if q, ok := s.hub.Last(sym); ok && time.Since(q.Time) < 15*time.Second {
		writeJSON(w, http.StatusOK, toJSON(q))
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	q, err := s.market.Quote(ctx, sym)
	if err != nil {
		marketErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, toJSON(q))
}

// bars: GET /api/market/bars/AAPL?range=1M  (chart data)
func (s *Server) bars(w http.ResponseWriter, r *http.Request, u store.User) {
	sym, ok := symbolFrom(w, r.PathValue("symbol"))
	if !ok {
		return
	}
	rng := market.Range(r.URL.Query().Get("range"))
	if rng == "" {
		rng = market.Day
	}
	if _, _, err := rng.Window(); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	bars, err := s.market.Bars(ctx, sym, rng)
	if err != nil {
		marketErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"symbol": sym, "range": rng, "bars": bars})
}

// search: GET /api/market/search?q=apple
func (s *Server) search(w http.ResponseWriter, r *http.Request, u store.User) {
	q := r.URL.Query().Get("q")
	if len(q) > 50 {
		writeErr(w, http.StatusBadRequest, errors.New("search is too long"))
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	assets, err := s.market.Search(ctx, q)
	if err != nil {
		marketErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, assets)
}

const maxStreamSymbols = 30 // room for the 4 index ETFs + a full 20-stock watchlist

// stream: GET /api/market/stream?symbols=AAPL,SPY
//
// Server-Sent Events (SSE): the browser opens ONE long-lived request and the
// server keeps writing "event: quote" messages down it whenever a price
// changes. Simpler than WebSockets for one-way updates, and built into every
// browser (the EventSource API).
func (s *Server) stream(w http.ResponseWriter, r *http.Request, u store.User) {
	var symbols []string
	for _, raw := range strings.Split(r.URL.Query().Get("symbols"), ",") {
		if raw == "" {
			continue
		}
		sym, ok := symbolFrom(w, raw)
		if !ok {
			return
		}
		symbols = append(symbols, sym)
	}
	if len(symbols) == 0 || len(symbols) > maxStreamSymbols {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("stream 1 to %d symbols", maxStreamSymbols))
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		serverErr(w, errors.New("streaming not supported"))
		return
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Accel-Buffering", "no") // tell proxies not to hold messages back
	w.WriteHeader(http.StatusOK)
	flusher.Flush()

	sub := s.hub.Subscribe(symbols)
	defer s.hub.Unsubscribe(sub) // tab closed -> stop sending to it

	// A comment line every 25s keeps the connection from being closed as idle.
	heartbeat := time.NewTicker(25 * time.Second)
	defer heartbeat.Stop()

	for {
		select {
		case <-r.Context().Done(): // the browser went away
			return
		case <-heartbeat.C:
			fmt.Fprint(w, ": keep-alive\n\n")
			flusher.Flush()
		case q := <-sub.C:
			data, _ := json.Marshal(toJSON(q))
			fmt.Fprintf(w, "event: quote\ndata: %s\n\n", data)
			flusher.Flush()
		}
	}
}
