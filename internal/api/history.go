package api

import (
	"context"
	"errors"
	"log"
	"net/http"
	"time"

	"github.com/oshiya0404/northfold/internal/market"
	"github.com/oshiya0404/northfold/internal/rules"
	"github.com/oshiya0404/northfold/internal/store"
)

// How often every trader's account value is saved for the history chart.
const snapshotEvery = 15 * time.Minute

// runSnapshots saves everyone's account value now, then every 15 minutes,
// until the server stops.
func (s *Server) runSnapshots(ctx context.Context) {
	tick := time.NewTicker(snapshotEvery)
	defer tick.Stop()
	for {
		if err := s.snapshotAll(ctx, s.now()); err != nil {
			log.Printf("snapshots: %v", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// snapshotAll values every trader's account and saves it. Prices are
// cached for this one run: if 500 users own AAPL, AAPL is looked up once.
func (s *Server) snapshotAll(ctx context.Context, now time.Time) error {
	ids, err := s.db.TraderIDs()
	if err != nil {
		return err
	}
	cache := map[string]market.Quote{}
	cached := func(ctx context.Context, sym string) (market.Quote, error) {
		if q, ok := cache[sym]; ok {
			return q, nil
		}
		q, err := s.livePrice(ctx, sym)
		if err == nil {
			cache[sym] = q
		}
		return q, err
	}
	at := now.Truncate(snapshotEvery) // round down, e.g. 2:07 -> 2:00
	for _, id := range ids {
		p, err := s.buildPortfolio(ctx, id, cached)
		if err != nil {
			return err
		}
		if err := s.db.SaveSnapshot(id, at, p.Total); err != nil {
			return err
		}
	}
	return nil
}

// Chart ranges for the portfolio, and how far apart to space the points.
var historyRanges = map[string]struct{ lookback, every time.Duration }{
	"1D":  {24 * time.Hour, snapshotEvery},
	"1W":  {7 * 24 * time.Hour, time.Hour},
	"1M":  {31 * 24 * time.Hour, 4 * time.Hour},
	"1Y":  {366 * 24 * time.Hour, 24 * time.Hour},
	"ALL": {0, 24 * time.Hour}, // 0 = from the beginning
}

type history struct {
	Range     string           `json:"range"`
	Points    []store.Snapshot `json:"points"`
	Change    rules.Cents      `json:"changeCents"` // last point - first point
	ChangePct float64          `json:"changePct"`
}

// GET /api/portfolio/history?range=1M
func (s *Server) portfolioHistory(w http.ResponseWriter, r *http.Request, u store.User) {
	name := r.URL.Query().Get("range")
	if name == "" {
		name = "1M"
	}
	rg, ok := historyRanges[name]
	if !ok {
		writeErr(w, http.StatusBadRequest, errors.New("range must be 1D, 1W, 1M, 1Y or ALL"))
		return
	}
	now := s.now()
	since := time.Time{}
	if rg.lookback > 0 {
		since = now.Add(-rg.lookback)
	}
	snaps, err := s.db.Snapshots(u.ID, since)
	if err != nil {
		serverErr(w, err)
		return
	}

	// Before the first snapshot is saved, start the line at the first trade:
	// the account was worth exactly $100,000 then (buying doesn't change
	// the total, it swaps cash for shares).
	if len(snaps) == 0 {
		first, err := s.db.FirstTradeAt(u.ID)
		if err != nil {
			serverErr(w, err)
			return
		}
		if !first.IsZero() && !first.Before(since) {
			snaps = append(snaps, store.Snapshot{At: first, Value: store.StartingCash})
		}
	}

	// Thin out the points: keep the LAST value in each time bucket (one per
	// day for 1Y). A year of 15-minute snapshots would be 35,000 points;
	// a chart only needs a few hundred.
	points := []store.Snapshot{}
	for _, sn := range snaps {
		if n := len(points); n > 0 && points[n-1].At.Truncate(rg.every).Equal(sn.At.Truncate(rg.every)) {
			points[n-1] = sn
			continue
		}
		points = append(points, sn)
	}

	// Finish the line at the live value right now.
	live, err := s.buildPortfolio(r.Context(), u.ID, s.livePrice)
	if err != nil {
		serverErr(w, err)
		return
	}
	points = append(points, store.Snapshot{At: now, Value: live.Total})

	h := history{Range: name, Points: points}
	h.Change = points[len(points)-1].Value - points[0].Value
	h.ChangePct = pctOf(h.Change, points[0].Value)
	writeJSON(w, http.StatusOK, h)
}
