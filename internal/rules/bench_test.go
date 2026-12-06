package rules

import (
	"math/rand/v2"
	"testing"
)

// TFSA room for someone with 100 deposits and withdrawals across 18 years.
func BenchmarkTFSARoom100Txns(b *testing.B) {
	rng := rand.New(rand.NewPCG(1, 1))
	txns := make([]Txn, 100)
	for i := range txns {
		txns[i] = Txn{Year: 2009 + rng.IntN(18), Kind: Deposit, Amount: Cents(rng.Int64N(5_000_00))}
	}
	b.ResetTimer()
	for range b.N {
		TFSARoom(1990, 2026, txns)
	}
}
