package store

import (
	"path/filepath"
	"testing"

	"github.com/oshiya0404/northfold/internal/rules"
)

func TestDataSurvivesRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "northfold.json")
	s, _ := Open(path)
	td, _ := s.AddAccount("TD", TFSA)
	if _, err := s.AddTransaction(td.ID, "2026-03-01", rules.Deposit, rules.Dollars(500)); err != nil {
		t.Fatal(err)
	}

	again, err := Open(path) // like restarting the app
	if err != nil {
		t.Fatal(err)
	}
	if len(again.Accounts()) != 1 || len(again.Transactions()) != 1 {
		t.Fatalf("data lost after reopen")
	}
}

func TestTxnsForCombinesInstitutions(t *testing.T) {
	s, _ := Open(filepath.Join(t.TempDir(), "n.json"))
	td, _ := s.AddAccount("TD", TFSA)
	ws, _ := s.AddAccount("Wealthsimple", TFSA)
	rr, _ := s.AddAccount("RBC", RRSP)
	s.AddTransaction(td.ID, "2026-03-01", rules.Deposit, rules.Dollars(5000))
	s.AddTransaction(ws.ID, "2026-06-01", rules.Deposit, rules.Dollars(5000))
	s.AddTransaction(rr.ID, "2026-06-01", rules.Deposit, rules.Dollars(1000))

	if got := len(s.TxnsFor(TFSA)); got != 2 {
		t.Fatalf("TFSA txns = %d, want 2 (TD + Wealthsimple)", got)
	}
	if got := len(s.TxnsFor(RRSP)); got != 1 {
		t.Fatalf("RRSP txns = %d, want 1", got)
	}
}

func TestValidation(t *testing.T) {
	s, _ := Open(filepath.Join(t.TempDir(), "n.json"))
	if _, err := s.AddAccount("TD", "SAVINGS"); err == nil {
		t.Error("unknown account type should fail")
	}
	a, _ := s.AddAccount("TD", TFSA)
	bad := []struct {
		date   string
		kind   rules.Kind
		amount rules.Cents
	}{
		{"03/01/2026", rules.Deposit, 100},
		{"2026-03-01", "gift", 100},
		{"2026-03-01", rules.Deposit, -5},
	}
	for _, b := range bad {
		if _, err := s.AddTransaction(a.ID, b.date, b.kind, b.amount); err == nil {
			t.Errorf("expected error for %+v", b)
		}
	}
	if _, err := s.AddTransaction(999, "2026-03-01", rules.Deposit, 100); err != ErrNotFound {
		t.Errorf("unknown account should be ErrNotFound, got %v", err)
	}
	if err := s.SetProfile(Profile{BirthYear: 2004, FHSAOpenedYear: 2020}); err == nil {
		t.Error("FHSA before 2023 should fail")
	}
}

func TestDeleteTransaction(t *testing.T) {
	s, _ := Open(filepath.Join(t.TempDir(), "n.json"))
	a, _ := s.AddAccount("TD", TFSA)
	tx, _ := s.AddTransaction(a.ID, "2026-03-01", rules.Deposit, 100)
	if err := s.DeleteTransaction(tx.ID); err != nil || len(s.Transactions()) != 0 {
		t.Fatalf("delete failed: %v", err)
	}
	if err := s.DeleteTransaction(tx.ID); err != ErrNotFound {
		t.Fatalf("second delete should be ErrNotFound")
	}
}
