package store

import (
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/oshiya0404/northfold/internal/rules"
)

// Double-entry bookkeeping (see migrations/004_ledger.sql for the idea).
//
// Every change to a user's money calls post() inside the SAME transaction
// as the change itself, so the books and the balances can never drift
// apart: either both are saved or neither is.

// Ledger account names.
const (
	acctCash     = "cash"
	acctReserved = "reserved"
	acctOpening  = "opening"
	acctPnL      = "realized_pnl"
)

func acctSecurities(symbol string) string { return "securities:" + symbol }

// line is one side of an entry: + debit, - credit.
type line struct {
	account string
	amount  rules.Cents
}

// ErrUnbalanced would mean a bug in our own code: an entry whose lines
// don't add up to zero is refused, so it can never be saved.
var ErrUnbalanced = errors.New("ledger entry does not balance")

// post writes one balanced entry. Lines of $0 are skipped.
func post(tx *sql.Tx, userID int, at time.Time, memo string, orderID int64, lines ...line) error {
	var sum rules.Cents
	var kept []line
	for _, l := range lines {
		sum += l.amount
		if l.amount != 0 {
			kept = append(kept, l)
		}
	}
	if sum != 0 {
		return fmt.Errorf("%w: %q is off by %v", ErrUnbalanced, memo, sum)
	}
	if len(kept) == 0 {
		return nil // nothing moved
	}
	var order any // NULL when the entry isn't tied to an order
	if orderID != 0 {
		order = orderID
	}
	res, err := tx.Exec(`INSERT INTO ledger_entries (user_id, at, memo, order_id) VALUES (?, ?, ?, ?)`,
		userID, ts(at), memo, order)
	if err != nil {
		return err
	}
	id, _ := res.LastInsertId()
	for _, l := range kept {
		if _, err := tx.Exec(`INSERT INTO ledger_lines (entry_id, account, amount_cents) VALUES (?, ?, ?)`,
			id, l.account, l.amount); err != nil {
			return err
		}
	}
	return nil
}

// balance is one account's total, read inside a transaction.
func balance(tx *sql.Tx, userID int, account string) (rules.Cents, error) {
	var b rules.Cents
	err := tx.QueryRow(`SELECT COALESCE(SUM(l.amount_cents), 0) FROM ledger_lines l
		JOIN ledger_entries e ON e.id = l.entry_id WHERE e.user_id = ? AND l.account = ?`, userID, account).Scan(&b)
	return b, err
}

// LedgerBalances adds up every account for a user, e.g.
// {"cash": 8500000, "securities:AAPL": 1500000, "opening": -10000000}.
func (s *DB) LedgerBalances(userID int) (map[string]rules.Cents, error) {
	rows, err := s.db.Query(`SELECT l.account, SUM(l.amount_cents) FROM ledger_lines l
		JOIN ledger_entries e ON e.id = l.entry_id WHERE e.user_id = ? GROUP BY l.account`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]rules.Cents{}
	for rows.Next() {
		var acct string
		var sum rules.Cents
		if err := rows.Scan(&acct, &sum); err != nil {
			return nil, err
		}
		if sum != 0 {
			out[acct] = sum
		}
	}
	return out, rows.Err()
}

// UnbalancedEntries returns the ids of entries whose lines don't sum to
// zero. post() makes this impossible; tests and audits check it anyway.
func (s *DB) UnbalancedEntries() ([]int, error) {
	rows, err := s.db.Query(`SELECT entry_id FROM ledger_lines GROUP BY entry_id HAVING SUM(amount_cents) <> 0`)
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

// ---------- reading the books ----------

// LedgerLine and LedgerEntry are the statement the user sees.
type LedgerLine struct {
	Account string      `json:"account"`
	Amount  rules.Cents `json:"amountCents"`
}

type LedgerEntry struct {
	ID      int          `json:"id"`
	At      string       `json:"at"`
	Memo    string       `json:"memo"`
	OrderID *int         `json:"orderId,omitempty"`
	Lines   []LedgerLine `json:"lines"`
}

// LedgerEntries returns the user's most recent entries, newest first.
func (s *DB) LedgerEntries(userID, limit int) ([]LedgerEntry, error) {
	rows, err := s.db.Query(`SELECT e.id, e.at, e.memo, e.order_id, l.account, l.amount_cents
		FROM (SELECT * FROM ledger_entries WHERE user_id = ? ORDER BY id DESC LIMIT ?) e
		JOIN ledger_lines l ON l.entry_id = e.id
		ORDER BY e.id DESC, l.amount_cents DESC`, userID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []LedgerEntry{}
	for rows.Next() {
		var e LedgerEntry
		var l LedgerLine
		if err := rows.Scan(&e.ID, &e.At, &e.Memo, &e.OrderID, &l.Account, &l.Amount); err != nil {
			return nil, err
		}
		// Rows come one per LINE; start a new entry when the id changes.
		if n := len(out); n > 0 && out[n-1].ID == e.ID {
			out[n-1].Lines = append(out[n-1].Lines, l)
			continue
		}
		e.Lines = []LedgerLine{l}
		out = append(out, e)
	}
	return out, rows.Err()
}

// RealizedPnL is the profit (positive) or loss (negative) from shares
// already sold. The ledger keeps profit as a credit (negative), so flip it.
func (s *DB) RealizedPnL(userID int) (rules.Cents, error) {
	var b rules.Cents
	err := s.db.QueryRow(`SELECT COALESCE(SUM(l.amount_cents), 0) FROM ledger_lines l
		JOIN ledger_entries e ON e.id = l.entry_id WHERE e.user_id = ? AND l.account = ?`, userID, acctPnL).Scan(&b)
	return -b, err
}

// Reconcile compares the ledger with the balances the app uses day to day
// (cash, money set aside, shares owned), the way a bank reconciles its books
// every night. An empty list means everything matches.
func (s *DB) Reconcile(userID int) ([]string, error) {
	// Read everything in ONE transaction so a trade happening at the same
	// moment can't make the two sides look different.
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	var problems []string
	books := map[string]rules.Cents{}
	rows, err := tx.Query(`SELECT l.account, SUM(l.amount_cents) FROM ledger_lines l
		JOIN ledger_entries e ON e.id = l.entry_id WHERE e.user_id = ? GROUP BY l.account`, userID)
	if err != nil {
		return nil, err
	}
	var total rules.Cents
	for rows.Next() {
		var acct string
		var sum rules.Cents
		if err := rows.Scan(&acct, &sum); err != nil {
			rows.Close()
			return nil, err
		}
		books[acct] = sum
		total += sum
	}
	rows.Close()
	if total != 0 {
		problems = append(problems, fmt.Sprintf("ledger accounts add up to %v instead of $0.00", total))
	}

	var cash, reserved rules.Cents
	err = tx.QueryRow(`SELECT cash_cents FROM paper_cash WHERE user_id = ?`, userID).Scan(&cash)
	if errors.Is(err, sql.ErrNoRows) {
		cash = 0 // hasn't traded yet: nothing on the books either
	} else if err != nil {
		return nil, err
	}
	if err := tx.QueryRow(`SELECT COALESCE(SUM(quantity * limit_price_cents), 0) FROM orders
		WHERE user_id = ? AND side = 'buy' AND status = 'open'`, userID).Scan(&reserved); err != nil {
		return nil, err
	}
	if books[acctCash] != cash {
		problems = append(problems, fmt.Sprintf("cash: ledger %v, balance %v", books[acctCash], cash))
	}
	if books[acctReserved] != reserved {
		problems = append(problems, fmt.Sprintf("money set aside: ledger %v, open orders %v", books[acctReserved], reserved))
	}

	held := map[string]bool{}
	hrows, err := tx.Query(`SELECT symbol FROM holdings WHERE user_id = ?`, userID)
	if err != nil {
		return nil, err
	}
	for hrows.Next() {
		var sym string
		if err := hrows.Scan(&sym); err != nil {
			hrows.Close()
			return nil, err
		}
		held[sym] = true
		if books[acctSecurities(sym)] <= 0 {
			problems = append(problems, fmt.Sprintf("%s: shares owned but no cost on the books", sym))
		}
	}
	hrows.Close()
	for acct, sum := range books {
		if sym, ok := strings.CutPrefix(acct, "securities:"); ok && sum != 0 && !held[sym] {
			problems = append(problems, fmt.Sprintf("%s: %v on the books but no shares owned", sym, sum))
		}
	}
	sort.Strings(problems)
	return problems, nil
}
