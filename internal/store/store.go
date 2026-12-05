// Package store is the Model layer: what Northfold remembers and where.
//
// Data is kept in one JSON file. That's enough for a single user and keeps
// the project dependency-free; the Store methods are the only way in or out,
// so swapping the file for PostgreSQL later doesn't touch the rest of the app.
package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/oshiya0404/northfold/internal/rules"
)

// AccountType is a kind of registered account.
type AccountType string

const (
	TFSA AccountType = "TFSA"
	FHSA AccountType = "FHSA"
	RRSP AccountType = "RRSP"
)

func (t AccountType) Valid() bool { return t == TFSA || t == FHSA || t == RRSP }

// Profile holds the few facts the CRA rules need about you.
type Profile struct {
	BirthYear      int         `json:"birthYear"`
	FHSAOpenedYear int         `json:"fhsaOpenedYear"` // 0 = no FHSA
	RRSPLimitNOA   rules.Cents `json:"rrspLimitNoaCents"`
}

// Account is one registered account at one institution, e.g. "TFSA at TD".
type Account struct {
	ID          int         `json:"id"`
	Institution string      `json:"institution"`
	Type        AccountType `json:"type"`
}

// Transaction is a deposit or withdrawal in one account.
type Transaction struct {
	ID        int         `json:"id"`
	AccountID int         `json:"accountId"`
	Date      string      `json:"date"` // YYYY-MM-DD
	Kind      rules.Kind  `json:"kind"`
	Amount    rules.Cents `json:"amountCents"`
}

type data struct {
	Profile      Profile       `json:"profile"`
	Accounts     []Account     `json:"accounts"`
	Transactions []Transaction `json:"transactions"`
	NextID       int           `json:"nextId"`
}

// Store is safe to use from many web requests at once (the mutex).
type Store struct {
	mu   sync.RWMutex
	path string
	d    data
}

var ErrNotFound = errors.New("not found")

// Open loads the JSON file, or starts empty if it doesn't exist yet.
func Open(path string) (*Store, error) {
	s := &Store{path: path, d: data{NextID: 1}}
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(b, &s.d); err != nil {
		return nil, fmt.Errorf("reading %s: %w", path, err)
	}
	return s, nil
}

// save writes to a temp file and renames it, so a crash mid-write can never
// leave a half-written, corrupted data file.
func (s *Store) save() error {
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(s.d, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}

func (s *Store) Profile() Profile {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.d.Profile
}

func (s *Store) SetProfile(p Profile) error {
	if p.BirthYear < 1900 || p.BirthYear > time.Now().Year() {
		return fmt.Errorf("birth year %d looks wrong", p.BirthYear)
	}
	if p.FHSAOpenedYear != 0 && p.FHSAOpenedYear < 2023 {
		return fmt.Errorf("FHSAs started in 2023")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.d.Profile = p
	return s.save()
}

func (s *Store) AddAccount(institution string, t AccountType) (Account, error) {
	if institution == "" || !t.Valid() {
		return Account{}, fmt.Errorf("need an institution and a type (TFSA, FHSA or RRSP)")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	a := Account{ID: s.d.NextID, Institution: institution, Type: t}
	s.d.NextID++
	s.d.Accounts = append(s.d.Accounts, a)
	return a, s.save()
}

func (s *Store) Accounts() []Account {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return append([]Account(nil), s.d.Accounts...)
}

func (s *Store) AddTransaction(accountID int, date string, kind rules.Kind, amount rules.Cents) (Transaction, error) {
	if _, err := time.Parse("2006-01-02", date); err != nil {
		return Transaction{}, fmt.Errorf("date must be YYYY-MM-DD")
	}
	if kind != rules.Deposit && kind != rules.Withdrawal {
		return Transaction{}, fmt.Errorf("kind must be deposit or withdrawal")
	}
	if amount <= 0 {
		return Transaction{}, fmt.Errorf("amount must be positive")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.account(accountID) == nil {
		return Transaction{}, ErrNotFound
	}
	t := Transaction{ID: s.d.NextID, AccountID: accountID, Date: date, Kind: kind, Amount: amount}
	s.d.NextID++
	s.d.Transactions = append(s.d.Transactions, t)
	return t, s.save()
}

func (s *Store) Transactions() []Transaction {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return append([]Transaction(nil), s.d.Transactions...)
}

func (s *Store) DeleteTransaction(id int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, t := range s.d.Transactions {
		if t.ID == id {
			s.d.Transactions = append(s.d.Transactions[:i], s.d.Transactions[i+1:]...)
			return s.save()
		}
	}
	return ErrNotFound
}

// TxnsFor returns every transaction of one account type, across ALL
// institutions, in the shape the rules package expects. This is the core
// idea of Northfold: the CRA limit is per person, not per bank.
func (s *Store) TxnsFor(t AccountType) []rules.Txn {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var out []rules.Txn
	for _, tx := range s.d.Transactions {
		if a := s.account(tx.AccountID); a != nil && a.Type == t {
			year, _ := time.Parse("2006-01-02", tx.Date)
			out = append(out, rules.Txn{Year: year.Year(), Kind: tx.Kind, Amount: tx.Amount})
		}
	}
	return out
}

func (s *Store) account(id int) *Account {
	for i := range s.d.Accounts {
		if s.d.Accounts[i].ID == id {
			return &s.d.Accounts[i]
		}
	}
	return nil
}
