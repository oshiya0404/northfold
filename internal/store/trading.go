package store

import (
	"database/sql"
	"errors"
	"time"

	"github.com/oshiya0404/northfold/internal/rules"
)

// Paper trading: pretend money, real prices. Every user starts with
// $100,000. Buying takes cash and adds shares; selling does the opposite.

const StartingCash rules.Cents = 100_000_00

// MaxShares caps one order, so a typo like 10000000 can't create silly
// numbers (and price × quantity always fits in an int64).
const MaxShares = 1_000_000

var (
	ErrNotEnoughCash   = errors.New("not enough cash for this order")
	ErrNotEnoughShares = errors.New("you don't own enough shares to sell that many")
	ErrBadOrder        = errors.New("order must be buy or sell, for 1 to 1,000,000 whole shares")
)

type Side string

const (
	Buy  Side = "buy"
	Sell Side = "sell"
)

// Order is one buy or sell request and what happened to it.
type Order struct {
	ID         int          `json:"id"`
	Symbol     string       `json:"symbol"`
	Side       Side         `json:"side"`
	Type       string       `json:"type"` // "market" or "limit"
	Quantity   int64        `json:"quantity"`
	LimitPrice *rules.Cents `json:"limitPriceCents,omitempty"` // nil for market orders
	Status     string       `json:"status"`                    // open, filled, cancelled, rejected
	FillPrice  *rules.Cents `json:"fillPriceCents,omitempty"`  // nil until filled
	CreatedAt  string       `json:"createdAt"`
	FilledAt   *string      `json:"filledAt,omitempty"`
}

// Holding is a stock the user owns right now.
type Holding struct {
	Symbol   string      `json:"symbol"`
	Quantity int64       `json:"quantity"`
	AvgCost  rules.Cents `json:"avgCostCents"` // average price paid per share
}

// ensureCash gives a user their starting $100k the first time they trade.
// INSERT OR IGNORE does nothing if the row already exists.
func ensureCash(tx *sql.Tx, userID int) error {
	_, err := tx.Exec(`INSERT OR IGNORE INTO paper_cash (user_id, cash_cents) VALUES (?, ?)`, userID, StartingCash)
	return err
}

// Cash returns the user's paper cash balance.
func (s *DB) Cash(userID int) (rules.Cents, error) {
	var c rules.Cents
	err := s.db.QueryRow(`SELECT cash_cents FROM paper_cash WHERE user_id = ?`, userID).Scan(&c)
	if errors.Is(err, sql.ErrNoRows) {
		return StartingCash, nil // hasn't traded yet
	}
	return c, err
}

// MarketOrder buys or sells right now at the given live price.
// Everything happens in ONE transaction: the cash, the shares and the
// order record all change together, or none of them do. Without that, a
// crash halfway could take your money and give you no shares.
func (s *DB) MarketOrder(userID int, symbol string, side Side, qty int64, price rules.Cents, now time.Time) (Order, error) {
	if (side != Buy && side != Sell) || qty < 1 || qty > MaxShares || price <= 0 {
		return Order{}, ErrBadOrder
	}
	tx, err := s.db.Begin()
	if err != nil {
		return Order{}, err
	}
	defer tx.Rollback()

	if err := fill(tx, userID, symbol, side, qty, price); err != nil {
		return Order{}, err
	}
	res, err := tx.Exec(`INSERT INTO orders (user_id, symbol, side, type, quantity, status, fill_price_cents, created_at, filled_at)
		VALUES (?, ?, ?, 'market', ?, 'filled', ?, ?, ?)`, userID, symbol, side, qty, price, ts(now), ts(now))
	if err != nil {
		return Order{}, err
	}
	id, _ := res.LastInsertId()
	if err := tx.Commit(); err != nil {
		return Order{}, err
	}
	at := ts(now)
	return Order{ID: int(id), Symbol: symbol, Side: side, Type: "market", Quantity: qty,
		Status: "filled", FillPrice: &price, CreatedAt: at, FilledAt: &at}, nil
}

// fill moves the cash and shares for one trade, inside the caller's
// transaction. Limit orders (next commit) will reuse it.
func fill(tx *sql.Tx, userID int, symbol string, side Side, qty int64, price rules.Cents) error {
	if err := ensureCash(tx, userID); err != nil {
		return err
	}
	total := price * rules.Cents(qty)

	var held int64
	var avg rules.Cents
	err := tx.QueryRow(`SELECT quantity, avg_cost_cents FROM holdings WHERE user_id = ? AND symbol = ?`,
		userID, symbol).Scan(&held, &avg)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}

	if side == Buy {
		// "AND cash_cents >= ?" makes the check and the update one step,
		// so two orders at the same moment can't both spend the same cash.
		res, err := tx.Exec(`UPDATE paper_cash SET cash_cents = cash_cents - ? WHERE user_id = ? AND cash_cents >= ?`,
			total, userID, total)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrNotEnoughCash
		}
		// New average cost = (old shares × old avg + new shares × price) / all shares.
		newQty := held + qty
		newAvg := (avg*rules.Cents(held) + total + rules.Cents(newQty)/2) / rules.Cents(newQty) // rounded
		_, err = tx.Exec(`INSERT INTO holdings (user_id, symbol, quantity, avg_cost_cents) VALUES (?, ?, ?, ?)
			ON CONFLICT (user_id, symbol) DO UPDATE SET quantity = excluded.quantity, avg_cost_cents = excluded.avg_cost_cents`,
			userID, symbol, newQty, newAvg)
		return err
	}

	// Selling: you can only sell what you own (no short selling).
	if held < qty {
		return ErrNotEnoughShares
	}
	if held == qty {
		_, err = tx.Exec(`DELETE FROM holdings WHERE user_id = ? AND symbol = ?`, userID, symbol)
	} else {
		// Selling doesn't change the average cost of the shares you keep.
		_, err = tx.Exec(`UPDATE holdings SET quantity = quantity - ? WHERE user_id = ? AND symbol = ?`, qty, userID, symbol)
	}
	if err != nil {
		return err
	}
	_, err = tx.Exec(`UPDATE paper_cash SET cash_cents = cash_cents + ? WHERE user_id = ?`, total, userID)
	return err
}

// Holdings returns what the user owns, alphabetically.
func (s *DB) Holdings(userID int) ([]Holding, error) {
	rows, err := s.db.Query(`SELECT symbol, quantity, avg_cost_cents FROM holdings WHERE user_id = ? ORDER BY symbol`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Holding{}
	for rows.Next() {
		var h Holding
		if err := rows.Scan(&h.Symbol, &h.Quantity, &h.AvgCost); err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

// Orders returns the user's most recent orders, newest first.
func (s *DB) Orders(userID, limit int) ([]Order, error) {
	rows, err := s.db.Query(`SELECT id, symbol, side, type, quantity, limit_price_cents, status, fill_price_cents, created_at, filled_at
		FROM orders WHERE user_id = ? ORDER BY id DESC LIMIT ?`, userID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Order{}
	for rows.Next() {
		var o Order
		if err := rows.Scan(&o.ID, &o.Symbol, &o.Side, &o.Type, &o.Quantity, &o.LimitPrice,
			&o.Status, &o.FillPrice, &o.CreatedAt, &o.FilledAt); err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, rows.Err()
}
