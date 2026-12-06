package api

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/oshiya0404/northfold/internal/store"
)

// GET /api/watchlist -> ["SPY","AAPL"]
func (s *Server) getWatchlist(w http.ResponseWriter, r *http.Request, u store.User) {
	list, err := s.db.Watchlist(u.ID)
	if err != nil {
		serverErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

// PUT /api/watchlist/AAPL  (PUT because adding twice changes nothing)
func (s *Server) addWatch(w http.ResponseWriter, r *http.Request, u store.User) {
	sym, ok := symbolFrom(w, r.PathValue("symbol"))
	if !ok {
		return
	}
	// Only real, priceable tickers go on the list: one quote call checks it
	// (and turns "SHOP.TO" into a helpful "use SHOP" message).
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	if _, err := s.market.Quote(ctx, sym); err != nil {
		marketErr(w, err)
		return
	}
	err := s.db.AddToWatchlist(u.ID, sym, s.now())
	switch {
	case errors.Is(err, store.ErrWatchlistFull):
		writeErr(w, http.StatusConflict, err)
		return
	case err != nil:
		serverErr(w, err)
		return
	}
	s.getWatchlist(w, r, u)
}

// DELETE /api/watchlist/AAPL
func (s *Server) removeWatch(w http.ResponseWriter, r *http.Request, u store.User) {
	sym, ok := symbolFrom(w, r.PathValue("symbol"))
	if !ok {
		return
	}
	if err := s.db.RemoveFromWatchlist(u.ID, sym); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeErr(w, http.StatusNotFound, errors.New("that stock isn't on your watchlist"))
			return
		}
		serverErr(w, err)
		return
	}
	s.getWatchlist(w, r, u)
}
