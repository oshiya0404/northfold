package rules

import "testing"

func TestTFSALimitKnownAndFutureYears(t *testing.T) {
	if got := TFSALimit(2015); got != Dollars(10000) {
		t.Fatalf("2015 limit = %v, want $10,000", got)
	}
	if got := TFSALimit(2030); got != Dollars(7000) {
		t.Fatalf("future year should reuse latest limit, got %v", got)
	}
	if got := TFSALimit(2005); got != 0 {
		t.Fatalf("no TFSA before 2009, got %v", got)
	}
}

func TestTFSARoomNoActivity(t *testing.T) {
	// Born 2004 -> turns 18 in 2022: 6,000 + 6,500 + 7,000 + 7,000 + 7,000
	got := TFSARoom(2004, 2026, nil).Room
	if want := Dollars(33500); got != want {
		t.Fatalf("room = %v, want %v", got, want)
	}
}

func TestTFSARoomEveryoneSince2009(t *testing.T) {
	// Anyone 18+ in 2009 and never contributed has the full lifetime total.
	got := TFSARoom(1980, 2026, nil).Room
	if want := Dollars(109000); got != want {
		t.Fatalf("room = %v, want %v", got, want)
	}
}

func TestTFSADepositsAcrossBanksAddUp(t *testing.T) {
	txns := []Txn{
		{Year: 2026, Kind: Deposit, Amount: Dollars(5000)}, // at TD
		{Year: 2026, Kind: Deposit, Amount: Dollars(5000)}, // at Wealthsimple
	}
	got := TFSARoom(2008, 2026, txns).Room // turned 18 in 2026: room 7,000
	if want := Dollars(-3000); got != want {
		t.Fatalf("room = %v, want %v (over-contributed)", got, want)
	}
}

func TestTFSAWithdrawalComesBackNextYearOnly(t *testing.T) {
	txns := []Txn{
		{Year: 2025, Kind: Deposit, Amount: Dollars(7000)},
		{Year: 2025, Kind: Withdrawal, Amount: Dollars(4000)},
	}
	// Same year: the withdrawal does NOT give room back yet.
	if got := TFSARoom(2007, 2025, txns).Room; got != 0 {
		t.Fatalf("2025 room = %v, want $0.00", got)
	}
	// Next year: 7,000 new room + 4,000 withdrawn last year.
	if got := TFSARoom(2007, 2026, txns).Room; got != Dollars(11000) {
		t.Fatalf("2026 room = %v, want $11,000.00", got)
	}
}

func TestCentsString(t *testing.T) {
	cases := map[Cents]string{
		0: "$0.00", 123456: "$1,234.56", -300000: "-$3,000.00", 100000000: "$1,000,000.00",
	}
	for in, want := range cases {
		if got := in.String(); got != want {
			t.Errorf("%d -> %q, want %q", in, got, want)
		}
	}
}
