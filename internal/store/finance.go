package store

import (
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/oshiya0404/northfold/internal/rules"
)

// Every query below filters by user_id. That one habit is what keeps users'
// money data apart: there is no method that can read "all accounts".

// ---------- profile ----------

// Profile returns the user's profile (all zeros if they haven't set one).
func (s *DB) Profile(userID int) (Profile, error) {
	var p Profile
	err := s.db.QueryRow(`SELECT birth_year, fhsa_opened_year, rrsp_limit_noa_cents
		FROM profiles WHERE user_id = ?`, userID).Scan(&p.BirthYear, &p.FHSAOpenedYear, &p.RRSPLimitNOA)
	if errors.Is(err, sql.ErrNoRows) {
		return Profile{}, nil
	}
	return p, err
}

func validateProfile(p Profile) error {
	if p.BirthYear < 1900 || p.BirthYear > time.Now().Year() {
		return fmt.Errorf("birth year %d looks wrong", p.BirthYear)
	}
	if p.FHSAOpenedYear != 0 && p.FHSAOpenedYear < 2023 {
		return fmt.Errorf("FHSAs started in 2023")
	}
	if p.RRSPLimitNOA < 0 {
		return fmt.Errorf("RRSP limit can't be negative")
	}
	return nil
}

// SetProfile creates the profile, or updates it if it exists ("upsert").
func (s *DB) SetProfile(userID int, p Profile) error {
	if err := validateProfile(p); err != nil {
		return err
	}
	_, err := s.db.Exec(`
		INSERT INTO profiles (user_id, birth_year, fhsa_opened_year, rrsp_limit_noa_cents)
		VALUES (?, ?, ?, ?)
		ON CONFLICT (user_id) DO UPDATE SET
			birth_year = excluded.birth_year,
			fhsa_opened_year = excluded.fhsa_opened_year,
			rrsp_limit_noa_cents = excluded.rrsp_limit_noa_cents`,
		userID, p.BirthYear, p.FHSAOpenedYear, p.RRSPLimitNOA)
	return err
}

// ---------- accounts ----------

func (s *DB) AddAccount(userID int, institution string, t AccountType) (Account, error) {
	if institution == "" || len(institution) > 100 || !t.Valid() {
		return Account{}, fmt.Errorf("need an institution and a type (TFSA, FHSA or RRSP)")
	}
	res, err := s.db.Exec(`INSERT INTO accounts (user_id, institution, type) VALUES (?, ?, ?)`,
		userID, institution, t)
	if err != nil {
		return Account{}, err
	}
	id, _ := res.LastInsertId()
	return Account{ID: int(id), Institution: institution, Type: t}, nil
}

func (s *DB) Accounts(userID int) ([]Account, error) {
	rows, err := s.db.Query(`SELECT id, institution, type FROM accounts WHERE user_id = ? ORDER BY id`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Account{} // empty list, not null, in JSON
	for rows.Next() {
		var a Account
		if err := rows.Scan(&a.ID, &a.Institution, &a.Type); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// ---------- transactions ----------

func (s *DB) AddTransaction(userID, accountID int, date string, kind rules.Kind, amount rules.Cents) (Transaction, error) {
	if _, err := time.Parse("2006-01-02", date); err != nil {
		return Transaction{}, fmt.Errorf("date must be YYYY-MM-DD")
	}
	if kind != rules.Deposit && kind != rules.Withdrawal {
		return Transaction{}, fmt.Errorf("kind must be deposit or withdrawal")
	}
	if amount <= 0 {
		return Transaction{}, fmt.Errorf("amount must be positive")
	}
	// INSERT ... SELECT only inserts if the account belongs to this user.
	// Someone guessing another user's account id inserts nothing.
	res, err := s.db.Exec(`
		INSERT INTO transactions (account_id, date, kind, amount_cents)
		SELECT id, ?, ?, ? FROM accounts WHERE id = ? AND user_id = ?`,
		date, kind, amount, accountID, userID)
	if err != nil {
		return Transaction{}, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return Transaction{}, ErrNotFound
	}
	id, _ := res.LastInsertId()
	return Transaction{ID: int(id), AccountID: accountID, Date: date, Kind: kind, Amount: amount}, nil
}

func (s *DB) Transactions(userID int) ([]Transaction, error) {
	rows, err := s.db.Query(`
		SELECT t.id, t.account_id, t.date, t.kind, t.amount_cents
		FROM transactions t JOIN accounts a ON a.id = t.account_id
		WHERE a.user_id = ?
		ORDER BY t.date DESC, t.id DESC`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Transaction{}
	for rows.Next() {
		var t Transaction
		if err := rows.Scan(&t.ID, &t.AccountID, &t.Date, &t.Kind, &t.Amount); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (s *DB) DeleteTransaction(userID, id int) error {
	res, err := s.db.Exec(`
		DELETE FROM transactions
		WHERE id = ? AND account_id IN (SELECT id FROM accounts WHERE user_id = ?)`, id, userID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// TxnsFor returns this user's transactions for one account type, across ALL
// their institutions, in the shape the rules package expects.
func (s *DB) TxnsFor(userID int, t AccountType) ([]rules.Txn, error) {
	rows, err := s.db.Query(`
		SELECT t.date, t.kind, t.amount_cents
		FROM transactions t JOIN accounts a ON a.id = t.account_id
		WHERE a.user_id = ? AND a.type = ?`, userID, t)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []rules.Txn
	for rows.Next() {
		var date string
		var tx rules.Txn
		if err := rows.Scan(&date, &tx.Kind, &tx.Amount); err != nil {
			return nil, err
		}
		tx.Year, _ = strconv.Atoi(date[:4]) // "2026-03-01" -> 2026
		out = append(out, tx)
	}
	return out, rows.Err()
}
