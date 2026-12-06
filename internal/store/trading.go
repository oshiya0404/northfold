package store

import (
	"database/sql"
	"errors"
	"fmt"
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
// INSERT OR IGNORE does nothing if the row already exists; only a real
// insert writes the "opening balance" entry to the ledger.
func ensureCash(tx *sql.Tx, userID int, now time.Time) error {
	res, err := tx.Exec(`INSERT OR IGNORE INTO paper_cash (user_id, cash_cents) VALUES (?, ?)`, userID, StartingCash)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil
	}
	return post(tx, userID, now, "Opening balance: $100,000 of practice money", 0,
		line{acctCash, StartingCash}, line{acctOpening, -StartingCash})
}

// money formats cents for ledger memos, e.g. "$230.00".
func money(c rules.Cents) string { return c.String() }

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

	// Save the order first so the ledger entry can point at it. If the
	// fill fails, the transaction is rolled back and the order disappears.
	res, err := tx.Exec(`INSERT INTO orders (user_id, symbol, side, type, quantity, status, fill_price_cents, created_at, filled_at)
		VALUES (?, ?, ?, 'market', ?, 'filled', ?, ?, ?)`, userID, symbol, side, qty, price, ts(now), ts(now))
	if err != nil {
		return Order{}, err
	}
	id, _ := res.LastInsertId()
	if err := fill(tx, userID, id, symbol, side, qty, price, now); err != nil {
		return Order{}, err
	}
	if err := tx.Commit(); err != nil {
		return Order{}, err
	}
	at := ts(now)
	return Order{ID: int(id), Symbol: symbol, Side: side, Type: "market", Quantity: qty,
		Status: "filled", FillPrice: &price, CreatedAt: at, FilledAt: &at}, nil
}

// fill moves the cash and shares for one trade, and records it in the
// ledger, inside the caller's transaction. Market orders and limit-order
// fills both use it.
func fill(tx *sql.Tx, userID int, orderID int64, symbol string, side Side, qty int64, price rules.Cents, now time.Time) error {
	if err := ensureCash(tx, userID, now); err != nil {
		return err
	}
	sec := acctSecurities(symbol)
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
		if _, err = tx.Exec(`INSERT INTO holdings (user_id, symbol, quantity, avg_cost_cents) VALUES (?, ?, ?, ?)
			ON CONFLICT (user_id, symbol) DO UPDATE SET quantity = excluded.quantity, avg_cost_cents = excluded.avg_cost_cents`,
			userID, symbol, newQty, newAvg); err != nil {
			return err
		}
		// Books: cash goes down, the value of shares owned (at cost) goes up.
		return post(tx, userID, now, fmt.Sprintf("Buy %d %s at %s", qty, symbol, money(price)), orderID,
			line{sec, total}, line{acctCash, -total})
	}

	// Selling: you can only sell what you own (no short selling), minus
	// shares already promised to open limit-sell orders.
	var promised int64
	if err := tx.QueryRow(`SELECT COALESCE(SUM(quantity), 0) FROM orders
		WHERE user_id = ? AND symbol = ? AND side = 'sell' AND status = 'open'`, userID, symbol).Scan(&promised); err != nil {
		return err
	}
	if held-promised < qty {
		return ErrNotEnoughShares
	}
	// What these shares cost: average cost × shares sold. When selling
	// everything, take the exact amount left on the books instead, so no
	// leftover cents from rounding the average stay behind.
	cost := avg * rules.Cents(qty)
	if held == qty {
		if cost, err = balance(tx, userID, sec); err != nil {
			return err
		}
		_, err = tx.Exec(`DELETE FROM holdings WHERE user_id = ? AND symbol = ?`, userID, symbol)
	} else {
		// Selling doesn't change the average cost of the shares you keep.
		_, err = tx.Exec(`UPDATE holdings SET quantity = quantity - ? WHERE user_id = ? AND symbol = ?`, qty, userID, symbol)
	}
	if err != nil {
		return err
	}
	if _, err = tx.Exec(`UPDATE paper_cash SET cash_cents = cash_cents + ? WHERE user_id = ?`, total, userID); err != nil {
		return err
	}
	// Books: cash comes in, the shares (at cost) go out, and the difference
	// is profit (a credit, negative) or loss (a debit, positive).
	return post(tx, userID, now, fmt.Sprintf("Sell %d %s at %s", qty, symbol, money(price)), orderID,
		line{acctCash, total}, line{sec, -cost}, line{acctPnL, cost - total})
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

// ---------- limit orders ----------
//
// A limit order says "buy only at $X or cheaper" or "sell only at $X or
// higher". It waits as 'open' until the live price gets there, then the
// matcher fills it.
//
// While a BUY waits, its cash is set aside ("reserved") so you can't spend
// the same money twice. A SELL reserves its shares the same way: fill()
// subtracts shares promised to open sells before allowing another sale.

var ErrNotOpen = errors.New("that order isn't open any more")

// LimitOrder places a waiting order.
func (s *DB) LimitOrder(userID int, symbol string, side Side, qty int64, limit rules.Cents, now time.Time) (Order, error) {
	if (side != Buy && side != Sell) || qty < 1 || qty > MaxShares || limit <= 0 {
		return Order{}, ErrBadOrder
	}
	tx, err := s.db.Begin()
	if err != nil {
		return Order{}, err
	}
	defer tx.Rollback()
	if err := ensureCash(tx, userID, now); err != nil {
		return Order{}, err
	}
	res, err := tx.Exec(`INSERT INTO orders (user_id, symbol, side, type, quantity, limit_price_cents, status, created_at)
		VALUES (?, ?, ?, 'limit', ?, ?, 'open', ?)`, userID, symbol, side, qty, limit, ts(now))
	if err != nil {
		return Order{}, err
	}
	id, _ := res.LastInsertId()

	if side == Buy {
		total := limit * rules.Cents(qty)
		res, err := tx.Exec(`UPDATE paper_cash SET cash_cents = cash_cents - ? WHERE user_id = ? AND cash_cents >= ?`,
			total, userID, total)
		if err != nil {
			return Order{}, err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return Order{}, ErrNotEnoughCash
		}
		// Books: move the money from "cash" to "reserved". Still yours, just not spendable.
		if err := post(tx, userID, now, fmt.Sprintf("Set aside for limit buy: %d %s at %s", qty, symbol, money(limit)), id,
			line{acctReserved, total}, line{acctCash, -total}); err != nil {
			return Order{}, err
		}
	} else {
		var held, promised int64
		if err := tx.QueryRow(`SELECT
			COALESCE((SELECT quantity FROM holdings WHERE user_id = ?1 AND symbol = ?2), 0),
			COALESCE((SELECT SUM(quantity) FROM orders WHERE user_id = ?1 AND symbol = ?2 AND side = 'sell' AND status = 'open'), 0)`,
			userID, symbol).Scan(&held, &promised); err != nil {
			return Order{}, err
		}
		// promised counts this new order too (it's already inserted).
		if held-promised < 0 {
			return Order{}, ErrNotEnoughShares
		}
	}

	if err := tx.Commit(); err != nil {
		return Order{}, err
	}
	return Order{ID: int(id), Symbol: symbol, Side: side, Type: "limit", Quantity: qty,
		LimitPrice: &limit, Status: "open", CreatedAt: ts(now)}, nil
}

// CancelOrder cancels one of the user's open orders and gives back any
// reserved cash. The user_id check means you can only cancel your own.
func (s *DB) CancelOrder(userID, orderID int) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var side Side
	var qty int64
	var limit rules.Cents
	err = tx.QueryRow(`SELECT side, quantity, limit_price_cents FROM orders WHERE id = ? AND user_id = ? AND status = 'open'`,
		orderID, userID).Scan(&side, &qty, &limit)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE orders SET status = 'cancelled' WHERE id = ?`, orderID); err != nil {
		return err
	}
	if side == Buy {
		total := limit * rules.Cents(qty)
		if _, err := tx.Exec(`UPDATE paper_cash SET cash_cents = cash_cents + ? WHERE user_id = ?`, total, userID); err != nil {
			return err
		}
		if err := post(tx, userID, time.Now(), fmt.Sprintf("Cancelled order %d: money set aside comes back", orderID), int64(orderID),
			line{acctCash, total}, line{acctReserved, -total}); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// OpenOrderSymbols lists every symbol that has a waiting order (any user),
// so the matcher knows which prices to watch.
func (s *DB) OpenOrderSymbols() ([]string, error) {
	rows, err := s.db.Query(`SELECT DISTINCT symbol FROM orders WHERE status = 'open' ORDER BY symbol`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var sym string
		if err := rows.Scan(&sym); err != nil {
			return nil, err
		}
		out = append(out, sym)
	}
	return out, rows.Err()
}

// FillLimitOrders fills every open order on this symbol that the live
// price has reached, oldest first (first come, first served). It returns
// how many were filled. A sell whose shares were sold some other way in
// the meantime is marked 'rejected'.
func (s *DB) FillLimitOrders(symbol string, price rules.Cents, now time.Time) (int, error) {
	// Buys fill when the price drops to the limit or below; sells when it
	// rises to the limit or above.
	rows, err := s.db.Query(`SELECT id FROM orders WHERE status = 'open' AND symbol = ?
		AND ((side = 'buy' AND ? <= limit_price_cents) OR (side = 'sell' AND ? >= limit_price_cents))
		ORDER BY id`, symbol, price, price)
	if err != nil {
		return 0, err
	}
	var ids []int
	for rows.Next() {
		var id int
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return 0, err
		}
		ids = append(ids, id)
	}
	rows.Close()

	filled := 0
	for _, id := range ids {
		ok, err := s.fillOne(id, price, now)
		if err != nil {
			return filled, err
		}
		if ok {
			filled++
		}
	}
	return filled, nil
}

// fillOne fills one order in its own transaction. It re-checks the order
// is still open, in case the user cancelled it a moment ago.
func (s *DB) fillOne(id int, price rules.Cents, now time.Time) (bool, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	var userID int
	var symbol string
	var side Side
	var qty int64
	var limit rules.Cents
	err = tx.QueryRow(`SELECT user_id, symbol, side, quantity, limit_price_cents FROM orders WHERE id = ? AND status = 'open'`,
		id).Scan(&userID, &symbol, &side, &qty, &limit)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil // cancelled or filled already
	}
	if err != nil {
		return false, err
	}

	// Mark it filled first, so fill() doesn't count it as "promised" shares.
	if _, err := tx.Exec(`UPDATE orders SET status = 'filled', fill_price_cents = ?, filled_at = ? WHERE id = ?`,
		price, ts(now), id); err != nil {
		return false, err
	}
	if side == Buy {
		// Give back the reserved cash; fill() then charges the real price,
		// which is the limit or better, so it always fits.
		total := limit * rules.Cents(qty)
		if _, err := tx.Exec(`UPDATE paper_cash SET cash_cents = cash_cents + ? WHERE user_id = ?`, total, userID); err != nil {
			return false, err
		}
		if err := post(tx, userID, now, fmt.Sprintf("Limit buy %d filled: release money set aside", id), int64(id),
			line{acctCash, total}, line{acctReserved, -total}); err != nil {
			return false, err
		}
	}
	err = fill(tx, userID, int64(id), symbol, side, qty, price, now)
	if errors.Is(err, ErrNotEnoughShares) {
		// Can't happen normally (shares are reserved), but never crash on it.
		if _, err := tx.Exec(`UPDATE orders SET status = 'rejected', fill_price_cents = NULL, filled_at = NULL WHERE id = ?`, id); err != nil {
			return false, err
		}
		return false, tx.Commit()
	}
	if err != nil {
		return false, err
	}
	return true, tx.Commit()
}

// Reserved is the cash set aside for the user's open limit buys.
// Total account value = cash + reserved + shares.
func (s *DB) Reserved(userID int) (rules.Cents, error) {
	var c rules.Cents
	err := s.db.QueryRow(`SELECT COALESCE(SUM(quantity * limit_price_cents), 0) FROM orders
		WHERE user_id = ? AND side = 'buy' AND status = 'open'`, userID).Scan(&c)
	return c, err
}

// ---------- portfolio history ----------

// Snapshot is the account's total value at one moment.
type Snapshot struct {
	At    time.Time   `json:"time"`
	Value rules.Cents `json:"valueCents"`
}

// TraderIDs lists users who have started paper trading.
func (s *DB) TraderIDs() ([]int, error) {
	rows, err := s.db.Query(`SELECT user_id FROM paper_cash ORDER BY user_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []int
	for rows.Next() {
		var id int
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// SaveSnapshot records the value at a time. Saving the same time twice
// keeps the newer value (upsert), so a restarted job can't make duplicates.
func (s *DB) SaveSnapshot(userID int, at time.Time, value rules.Cents) error {
	_, err := s.db.Exec(`INSERT INTO portfolio_snapshots (user_id, at, value_cents) VALUES (?, ?, ?)
		ON CONFLICT (user_id, at) DO UPDATE SET value_cents = excluded.value_cents`, userID, ts(at), value)
	return err
}

// Snapshots returns the user's values since a time, oldest first.
// Times are stored as RFC 3339 text in UTC, which sorts correctly as text.
func (s *DB) Snapshots(userID int, since time.Time) ([]Snapshot, error) {
	rows, err := s.db.Query(`SELECT at, value_cents FROM portfolio_snapshots WHERE user_id = ? AND at >= ? ORDER BY at`,
		userID, ts(since))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Snapshot{}
	for rows.Next() {
		var at string
		var sn Snapshot
		if err := rows.Scan(&at, &sn.Value); err != nil {
			return nil, err
		}
		if sn.At, err = time.Parse(time.RFC3339, at); err != nil {
			return nil, err
		}
		out = append(out, sn)
	}
	return out, rows.Err()
}

// FirstTradeAt is when the user placed their first order (zero if never).
// The portfolio chart starts there, at the $100,000 starting value.
func (s *DB) FirstTradeAt(userID int) (time.Time, error) {
	var at sql.NullString
	if err := s.db.QueryRow(`SELECT MIN(created_at) FROM orders WHERE user_id = ?`, userID).Scan(&at); err != nil {
		return time.Time{}, err
	}
	if !at.Valid {
		return time.Time{}, nil
	}
	return time.Parse(time.RFC3339, at.String)
}

// BoughtSince returns the shares bought (and what they cost) since a time.
// Used for "today's change": shares bought today count from what you paid,
// not from yesterday's closing price.
func (s *DB) BoughtSince(userID int, symbol string, since time.Time) (qty int64, cost rules.Cents, err error) {
	err = s.db.QueryRow(`SELECT COALESCE(SUM(quantity), 0), COALESCE(SUM(quantity * fill_price_cents), 0) FROM orders
		WHERE user_id = ? AND symbol = ? AND side = 'buy' AND status = 'filled' AND filled_at >= ?`,
		userID, symbol, ts(since)).Scan(&qty, &cost)
	return qty, cost, err
}
