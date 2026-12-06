package store

import (
	"testing"

	"github.com/oshiya0404/northfold/internal/rules"
)

func TestProfileUpsert(t *testing.T) {
	s := newTestDB(t)
	u, _ := s.CreateUser("a@example.com", "h")

	if p, err := s.Profile(u.ID); err != nil || p.BirthYear != 0 {
		t.Fatalf("new user should have an empty profile: %+v %v", p, err)
	}
	s.SetProfile(u.ID, Profile{BirthYear: 2003})
	s.SetProfile(u.ID, Profile{BirthYear: 2003, FHSAOpenedYear: 2025, RRSPLimitNOA: rules.Dollars(5400)})
	p, _ := s.Profile(u.ID)
	if p.FHSAOpenedYear != 2025 || p.RRSPLimitNOA != rules.Dollars(5400) {
		t.Fatalf("second save should update, got %+v", p)
	}
	if err := s.SetProfile(u.ID, Profile{BirthYear: 1800}); err == nil {
		t.Error("bad birth year accepted")
	}
}

func TestTxnsForCombinesBanksPerUser(t *testing.T) {
	s := newTestDB(t)
	u, _ := s.CreateUser("a@example.com", "h")
	td, _ := s.AddAccount(u.ID, "TD", TFSA)
	ws, _ := s.AddAccount(u.ID, "Wealthsimple", TFSA)
	rr, _ := s.AddAccount(u.ID, "RBC", RRSP)
	s.AddTransaction(u.ID, td.ID, "2026-03-01", rules.Deposit, rules.Dollars(5000))
	s.AddTransaction(u.ID, ws.ID, "2026-06-01", rules.Deposit, rules.Dollars(5000))
	s.AddTransaction(u.ID, rr.ID, "2026-06-01", rules.Deposit, rules.Dollars(1000))

	tfsa, err := s.TxnsFor(u.ID, TFSA)
	if err != nil || len(tfsa) != 2 || tfsa[0].Year != 2026 {
		t.Fatalf("TFSA txns = %+v (%v), want 2 from 2026", tfsa, err)
	}
}

// The most important test in this file: user B must never see or change user A's money.
func TestUsersCannotTouchEachOthersData(t *testing.T) {
	s := newTestDB(t)
	alice, _ := s.CreateUser("alice@example.com", "h")
	bob, _ := s.CreateUser("bob@example.com", "h")
	acct, _ := s.AddAccount(alice.ID, "TD", TFSA)
	tx, _ := s.AddTransaction(alice.ID, acct.ID, "2026-01-01", rules.Deposit, rules.Dollars(100))

	if accts, _ := s.Accounts(bob.ID); len(accts) != 0 {
		t.Fatal("Bob can see Alice's accounts")
	}
	if txns, _ := s.Transactions(bob.ID); len(txns) != 0 {
		t.Fatal("Bob can see Alice's transactions")
	}
	if _, err := s.AddTransaction(bob.ID, acct.ID, "2026-01-02", rules.Deposit, 1); err != ErrNotFound {
		t.Fatalf("Bob deposited into Alice's account: %v", err)
	}
	if err := s.DeleteTransaction(bob.ID, tx.ID); err != ErrNotFound {
		t.Fatalf("Bob deleted Alice's transaction: %v", err)
	}
	if txns, _ := s.Transactions(alice.ID); len(txns) != 1 {
		t.Fatal("Alice's data changed")
	}
}

func TestEmptyListsAreNotNil(t *testing.T) {
	s := newTestDB(t)
	u, _ := s.CreateUser("a@example.com", "h")
	accts, _ := s.Accounts(u.ID)
	txns, _ := s.Transactions(u.ID)
	if accts == nil || txns == nil {
		t.Fatal("empty lists should be [] in JSON, not null")
	}
}

func TestFinanceValidation(t *testing.T) {
	s := newTestDB(t)
	u, _ := s.CreateUser("a@example.com", "h")
	if _, err := s.AddAccount(u.ID, "TD", "SAVINGS"); err == nil {
		t.Error("unknown account type accepted")
	}
	a, _ := s.AddAccount(u.ID, "TD", TFSA)
	bad := []struct {
		date   string
		kind   rules.Kind
		amount rules.Cents
	}{
		{"03/01/2026", rules.Deposit, 100},
		{"2026-03-01", "gift", 100},
		{"2026-03-01", rules.Deposit, 0},
	}
	for _, b := range bad {
		if _, err := s.AddTransaction(u.ID, a.ID, b.date, b.kind, b.amount); err == nil {
			t.Errorf("accepted %+v", b)
		}
	}
	if err := s.DeleteTransaction(u.ID, 12345); err != ErrNotFound {
		t.Errorf("deleting a missing transaction: %v", err)
	}
}
