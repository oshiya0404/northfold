package store

import (
	"database/sql"
	"errors"
	"fmt"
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
