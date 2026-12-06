package store

import (
	"errors"
	"fmt"
	"math/rand/v2"
	"sync"
	"testing"
	"time"

	"github.com/oshiya0404/northfold/internal/rules"
)

// The stress test: many goroutines hammer the trading engine at the same
// time (market buys and sells, limit orders, cancels, and the matcher
// filling orders) and afterwards we check that no money or shares were
// created or destroyed.
//
// It uses a fixed random seed, so a failure can be replayed exactly.
// Run with -race to also catch unsafe memory access.

var symbols = []string{"AAPL", "SHOP", "RY", "TD"}

func TestStressNoMoneyCreatedOrLost(t *testing.T) {
	if testing.Short() {
		t.Skip("stress test")
	}
	s := newTestDB(t)
	// 10 rounds × 40 goroutines × 10 operations = 4,000 operations. The
	// books are checked after EVERY round, not just at the end: a bug can
	// break the books and a later operation can hide it again.
	const users, rounds, workers, opsPerWorker = 5, 10, 40, 10

	var ids []int
	for i := range users {
		u, _ := s.CreateUser(fmt.Sprintf("u%d@example.com", i), "h")
		ids = append(ids, u.ID)
	}

	var mu sync.Mutex
	outcomes := map[string]int{}
	count := func(what string) { mu.Lock(); outcomes[what]++; mu.Unlock() }

	var elapsed time.Duration
	for round := range rounds {
		start := time.Now()
		var wg sync.WaitGroup
		for w := range workers {
			wg.Add(1)
			go func() {
				defer wg.Done()
				rng := rand.New(rand.NewPCG(uint64(round), uint64(w))) // seeded: failures can be replayed
				for range opsPerWorker {
					user := ids[rng.IntN(len(ids))]
					sym := symbols[rng.IntN(len(symbols))]
					price := rules.Cents(50_00 + rng.IntN(150_00)) // $50 to $200
					qty := int64(1 + rng.IntN(300))
					side := Buy
					if rng.IntN(2) == 0 {
						side = Sell
					}
					var err error
					switch rng.IntN(10) {
					case 0, 1, 2, 3: // 40%: market order
						_, err = s.MarketOrder(user, sym, side, qty, price, time.Now())
					case 4, 5, 6: // 30%: limit order
						_, err = s.LimitOrder(user, sym, side, qty, price, time.Now())
					case 7, 8: // 20%: the matcher sees a new price
						_, err = s.FillLimitOrders(sym, price, time.Now())
					case 9: // 10%: cancel one of this user's orders (maybe not open any more)
						orders, _ := s.Orders(user, 20)
						if len(orders) > 0 {
							err = s.CancelOrder(user, orders[rng.IntN(len(orders))].ID)
						}
					}
					switch {
					case err == nil:
						count("ok")
					case errors.Is(err, ErrNotEnoughCash), errors.Is(err, ErrNotEnoughShares), errors.Is(err, ErrNotFound):
						count("refused (correctly)")
					default:
						t.Errorf("unexpected error: %v", err)
					}
				}
			}()
		}
		wg.Wait()
		elapsed += time.Since(start)

		for _, id := range ids {
			checkBooksBalance(t, s, id)
		}
		if t.Failed() {
			t.Fatalf("books broken after round %d", round+1)
		}
	}
	total := rounds * workers * opsPerWorker
	t.Logf("%d operations from %d goroutines in %v (%.0f ops/s): %v",
		total, workers, elapsed.Round(time.Millisecond), float64(total)/elapsed.Seconds(), outcomes)
}

// checkBooksBalance recomputes everything from the order history (the
// "source of truth") and compares it with the balances the engine keeps.
func checkBooksBalance(t *testing.T, s *DB, userID int) {
	t.Helper()
	cash, _ := s.Cash(userID)
	reserved, _ := s.Reserved(userID)
	holdings, _ := s.Holdings(userID)
	orders, _ := s.Orders(userID, 1_000_000)

	var spent, received rules.Cents
	shares := map[string]int64{}
	openSells := map[string]int64{}
	for _, o := range orders {
		switch {
		case o.Status == "filled" && o.Side == Buy:
			spent += *o.FillPrice * rules.Cents(o.Quantity)
			shares[o.Symbol] += o.Quantity
		case o.Status == "filled" && o.Side == Sell:
			received += *o.FillPrice * rules.Cents(o.Quantity)
			shares[o.Symbol] -= o.Quantity
		case o.Status == "open" && o.Side == Sell:
			openSells[o.Symbol] += o.Quantity
		case o.Status == "rejected":
			// Only possible if shares promised to a waiting sell were sold
			// some other way: the reservation rule was broken.
			t.Errorf("user %d: order %d was rejected at fill time", userID, o.ID)
		}
	}

	// 1. Money: what you started with, minus buys, plus sells, must equal
	//    the cash you have plus the cash set aside. To the cent.
	if want := StartingCash - spent + received; cash+reserved != want {
		t.Errorf("user %d: cash %v + reserved %v = %v, but the order history says %v",
			userID, cash, reserved, cash+reserved, want)
	}
	// 2. Nothing negative.
	if cash < 0 || reserved < 0 {
		t.Errorf("user %d: negative balance: cash %v reserved %v", userID, cash, reserved)
	}
	// 3. Shares: every holding matches buys minus sells, and no stock is
	//    promised to more waiting sells than you own.
	held := map[string]int64{}
	for _, h := range holdings {
		held[h.Symbol] = h.Quantity
	}
	// 4. The double-entry ledger agrees with the balances, and every entry
	//    in it adds up to zero.
	books, _ := s.LedgerBalances(userID)
	if books[acctCash] != cash || books[acctReserved] != reserved {
		t.Errorf("user %d: ledger says cash %v reserved %v, balances say %v and %v",
			userID, books[acctCash], books[acctReserved], cash, reserved)
	}
	var sum rules.Cents
	for _, b := range books {
		sum += b
	}
	if sum != 0 {
		t.Errorf("user %d: ledger accounts add up to %v, not zero", userID, sum)
	}
	if problems, err := s.Reconcile(userID); err != nil || len(problems) > 0 {
		t.Errorf("user %d: reconcile: %v %v", userID, problems, err)
	}
	if bad, _ := s.UnbalancedEntries(); len(bad) > 0 {
		t.Errorf("unbalanced ledger entries: %v", bad)
	}
	for _, sym := range symbols {
		if (books[acctSecurities(sym)] != 0) != (held[sym] != 0) {
			t.Errorf("user %d %s: ledger cost %v but holding %d shares", userID, sym, books[acctSecurities(sym)], held[sym])
		}
		if held[sym] != shares[sym] {
			t.Errorf("user %d %s: holding %d shares, order history says %d", userID, sym, held[sym], shares[sym])
		}
		if openSells[sym] > held[sym] {
			t.Errorf("user %d %s: %d shares promised to sells but only %d owned", userID, sym, openSells[sym], held[sym])
		}
	}
}
