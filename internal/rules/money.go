// Package rules holds the CRA contribution-room math. It has no web or
// database code, so every rule can be unit-tested on its own.
package rules

import "fmt"

// Cents stores money as a whole number of cents.
// Never use float64 for money: 0.1 + 0.2 != 0.3 in floating point.
type Cents int64

// Dollars converts whole dollars to Cents.
func Dollars(d int64) Cents { return Cents(d * 100) }

// String formats cents as "$1,234.56" (negative as "-$1,234.56").
func (c Cents) String() string {
	sign := ""
	if c < 0 {
		sign, c = "-", -c
	}
	whole, frac := int64(c)/100, int64(c)%100
	s := fmt.Sprintf("%d", whole)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return fmt.Sprintf("%s$%s.%02d", sign, s, frac)
}

// Kind is what happened to money in an account.
type Kind string

const (
	Deposit    Kind = "deposit"
	Withdrawal Kind = "withdrawal"
)

// Txn is one deposit or withdrawal, at any institution.
type Txn struct {
	Year   int
	Kind   Kind
	Amount Cents
}
