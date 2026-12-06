package api

import (
	"context"
	"errors"
	"log"
	"net/http"
	"strconv"
	"time"

	"github.com/oshiya0404/northfold/internal/market"
	"github.com/oshiya0404/northfold/internal/rules"
	"github.com/oshiya0404/northfold/internal/store"
)

// livePrice reuses the hub's price if it's under 15 seconds old, otherwise
// asks the data provider. It also proves the ticker is real.
func (s *Server) livePrice(ctx context.Context, sym string) (market.Quote, error) {
	if q, ok := s.hub.Last(sym); ok && time.Since(q.Time) < 15*time.Second {
		return q, nil
	}
	return s.market.Quote(ctx, sym)
}

type orderRequest struct {
	Symbol     string      `json:"symbol"`
	Side       store.Side  `json:"side"`     // "buy" or "sell"
	Type       string      `json:"type"`     // "market" or "limit"
	Quantity   int64       `json:"quantity"` // whole shares
	LimitPrice rules.Cents `json:"limitPriceCents"`
}

// POST /api/orders  {"symbol":"AAPL","side":"buy","type":"market","quantity":5}
func (s *Server) placeOrder(w http.ResponseWriter, r *http.Request, u store.User) {
	var req orderRequest
	if err := readJSON(w, r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	sym, ok := symbolFrom(w, req.Symbol)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	q, err := s.livePrice(ctx, sym)
	if err != nil {
		marketErr(w, err)
		return
	}

	var o store.Order
	switch req.Type {
	case "market":
		// The price comes from OUR server, never from the browser: otherwise
		// anyone could send "buy at $0.01".
		o, err = s.db.MarketOrder(u.ID, sym, req.Side, req.Quantity, rules.Cents(q.Price), s.now())
	case "limit":
		o, err = s.db.LimitOrder(u.ID, sym, req.Side, req.Quantity, req.LimitPrice, s.now())
		if err == nil && time.Since(q.Time) < 15*time.Minute {
			// Already past the limit (e.g. "buy at $200" when it's $190)?
			// Then it fills right away, like at a real broker.
			s.db.FillLimitOrders(sym, rules.Cents(q.Price), s.now())
			o = s.findOrder(u.ID, o)
		}
	default:
		writeErr(w, http.StatusBadRequest, errors.New(`type must be "market" or "limit"`))
		return
	}
	switch {
	case errors.Is(err, store.ErrBadOrder):
		writeErr(w, http.StatusBadRequest, err)
	case errors.Is(err, store.ErrNotEnoughCash), errors.Is(err, store.ErrNotEnoughShares):
		// 422: the request is well-formed but can't be done.
		writeErr(w, http.StatusUnprocessableEntity, err)
	case err != nil:
		serverErr(w, err)
	default:
		writeJSON(w, http.StatusCreated, o)
	}
}

// findOrder re-reads an order after it may have filled.
func (s *Server) findOrder(userID int, o store.Order) store.Order {
	recent, err := s.db.Orders(userID, 20)
	if err == nil {
		for _, x := range recent {
			if x.ID == o.ID {
				return x
			}
		}
	}
	return o
}

// GET /api/orders -> the user's last 100 orders, newest first
func (s *Server) listOrders(w http.ResponseWriter, r *http.Request, u store.User) {
	orders, err := s.db.Orders(u.ID, 100)
	if err != nil {
		serverErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, orders)
}

// DELETE /api/orders/12 -> cancel a waiting order
func (s *Server) cancelOrder(w http.ResponseWriter, r *http.Request, u store.User) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, errors.New("bad order id"))
		return
	}
	if err := s.db.CancelOrder(u.ID, id); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeErr(w, http.StatusNotFound, errors.New("no open order with that id"))
			return
		}
		serverErr(w, err)
		return
	}
	s.listOrders(w, r, u)
}

// ---------- portfolio: what you own and how it's doing ----------

type position struct {
	store.Holding
	Price       rules.Cents `json:"priceCents"`     // live price per share
	Value       rules.Cents `json:"valueCents"`     // price × shares
	Cost        rules.Cents `json:"costCents"`      // what you paid in total
	Gain        rules.Cents `json:"gainCents"`      // value - cost ("unrealized" P&L)
	GainPct     float64     `json:"gainPct"`        //
	DayChange   rules.Cents `json:"dayChangeCents"` // how much it moved today
	WeightPct   float64     `json:"weightPct"`      // share of your total account
	PriceIsLive bool        `json:"priceIsLive"`    // false = data provider failed, showing cost instead
}

type portfolio struct {
	Cash     rules.Cents `json:"cashCents"`     // free to spend ("buying power")
	Reserved rules.Cents `json:"reservedCents"` // set aside for open limit buys
	Invested rules.Cents `json:"investedCents"` // live value of all shares
	Total    rules.Cents `json:"totalCents"`    // cash + reserved + shares
	Starting rules.Cents `json:"startingCents"`
	Gain     rules.Cents `json:"gainCents"` // total - starting: all-time profit or loss
	GainPct  float64     `json:"gainPct"`
	// The all-time gain, split in two:
	Realized   rules.Cents `json:"realizedCents"`   // locked in by selling (from the ledger)
	Unrealized rules.Cents `json:"unrealizedCents"` // on paper: shares you still own, at today's price
	DayChange  rules.Cents `json:"dayChangeCents"`
	Positions  []position  `json:"positions"`
}

func pctOf(part, whole rules.Cents) float64 {
	if whole == 0 {
		return 0
	}
	return float64(part) / float64(whole) * 100
}

// GET /api/portfolio
func (s *Server) getPortfolio(w http.ResponseWriter, r *http.Request, u store.User) {
	p, err := s.buildPortfolio(r.Context(), u.ID, s.livePrice)
	if err != nil {
		serverErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, p)
}

// priceFunc looks up a live price. Passing it in lets the snapshot job
// share one price lookup across every user who owns the same stock.
type priceFunc func(ctx context.Context, sym string) (market.Quote, error)

func (s *Server) buildPortfolio(ctx context.Context, userID int, priceOf priceFunc) (portfolio, error) {
	cash, err := s.db.Cash(userID)
	if err != nil {
		return portfolio{}, err
	}
	reserved, err := s.db.Reserved(userID)
	if err != nil {
		return portfolio{}, err
	}
	holdings, err := s.db.Holdings(userID)
	if err != nil {
		return portfolio{}, err
	}

	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	p := portfolio{Cash: cash, Reserved: reserved, Starting: store.StartingCash, Positions: []position{}}
	for _, h := range holdings {
		pos := position{Holding: h, Cost: h.AvgCost * rules.Cents(h.Quantity), Price: h.AvgCost}
		if q, err := priceOf(ctx, h.Symbol); err == nil {
			pos.Price, pos.PriceIsLive = rules.Cents(q.Price), true
			// Today's change: shares held since yesterday move from
			// yesterday's close; shares bought today move from what you paid.
			newQty, newCost, err := s.db.BoughtSince(userID, h.Symbol, lastClose(s.now()))
			if err != nil {
				return portfolio{}, err
			}
			if newQty > h.Quantity { // some were sold again: count the rest at their average price
				newCost = newCost * rules.Cents(h.Quantity) / rules.Cents(newQty)
				newQty = h.Quantity
			}
			oldQty := rules.Cents(h.Quantity - newQty)
			pos.DayChange = oldQty*rules.Cents(q.Change()) + (pos.Price*rules.Cents(newQty) - newCost)
		}
		// If the price can't be fetched we still show the holding, valued at
		// what you paid, and flag it, rather than failing the whole page.
		pos.Value = pos.Price * rules.Cents(h.Quantity)
		pos.Gain = pos.Value - pos.Cost
		pos.GainPct = pctOf(pos.Gain, pos.Cost)
		p.Invested += pos.Value
		p.DayChange += pos.DayChange
		p.Positions = append(p.Positions, pos)
	}
	if p.Realized, err = s.db.RealizedPnL(userID); err != nil {
		return portfolio{}, err
	}
	for _, pos := range p.Positions {
		p.Unrealized += pos.Gain
	}
	p.Total = p.Cash + p.Reserved + p.Invested
	p.Gain = p.Total - p.Starting
	p.GainPct = pctOf(p.Gain, p.Starting)
	for i := range p.Positions {
		p.Positions[i].WeightPct = pctOf(p.Positions[i].Value, p.Total)
	}
	return p, nil
}

// lastClose is the most recent 4 pm New York market close before t:
// where "today" starts for a stock's daily change.
func lastClose(t time.Time) time.Time {
	ny, err := time.LoadLocation("America/New_York")
	if err != nil {
		ny = time.FixedZone("ET", -5*3600)
	}
	local := t.In(ny)
	c := time.Date(local.Year(), local.Month(), local.Day(), 16, 0, 0, 0, ny)
	if !c.Before(t) {
		c = c.AddDate(0, 0, -1)
	}
	return c
}

// GET /api/ledger -> the user's statement: every entry with its lines,
// account totals, and whether the books reconcile.
func (s *Server) getLedger(w http.ResponseWriter, r *http.Request, u store.User) {
	entries, err := s.db.LedgerEntries(u.ID, 200)
	if err != nil {
		serverErr(w, err)
		return
	}
	balances, err := s.db.LedgerBalances(u.ID)
	if err != nil {
		serverErr(w, err)
		return
	}
	problems, err := s.db.Reconcile(u.ID)
	if err != nil {
		serverErr(w, err)
		return
	}
	if len(problems) > 0 {
		log.Printf("RECONCILE FAILED for user %d: %v", u.ID, problems) // a bug: someone must look
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"reconciled": len(problems) == 0,
		"problems":   problems,
		"balances":   balances,
		"entries":    entries,
	})
}
