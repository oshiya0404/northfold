package store

import (
	"errors"

	"github.com/oshiya0404/northfold/internal/rules"
)

// These types describe what Northfold stores. They're shared by every
// storage backend (the old JSON file and the new SQL database).

// ErrNotFound means the thing doesn't exist, or doesn't belong to this user.
var ErrNotFound = errors.New("not found")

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
