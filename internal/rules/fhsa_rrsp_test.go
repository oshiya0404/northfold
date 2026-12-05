package rules

import "testing"

func dep(year int, d int64) Txn { return Txn{Year: year, Kind: Deposit, Amount: Dollars(d)} }

func TestFHSAFirstYearIs8000(t *testing.T) {
	if got := FHSARoom(2026, 2026, nil).Room; got != Dollars(8000) {
		t.Fatalf("room = %v, want $8,000", got)
	}
}

func TestFHSACarryForwardIsCappedAt8000(t *testing.T) {
	// Opened 2023, never contributed. 2024 = 8,000 + 8,000 carry = 16,000,
	// and it stays 16,000 (not 24,000) because carry-forward is capped.
	if got := FHSARoom(2023, 2024, nil).Room; got != Dollars(16000) {
		t.Fatalf("2024 room = %v, want $16,000", got)
	}
	if got := FHSARoom(2023, 2026, nil).Room; got != Dollars(16000) {
		t.Fatalf("2026 room = %v, want $16,000", got)
	}
}

func TestFHSAPartialUseCarriesTheRest(t *testing.T) {
	r := FHSARoom(2025, 2026, []Txn{dep(2025, 3000)})
	if r.CarryForward != Dollars(5000) || r.Room != Dollars(13000) {
		t.Fatalf("carry %v room %v, want $5,000 and $13,000", r.CarryForward, r.Room)
	}
}

func TestFHSALifetimeCap(t *testing.T) {
	txns := []Txn{dep(2023, 8000), dep(2024, 8000), dep(2025, 8000), dep(2026, 8000)}
	if got := FHSARoom(2023, 2027, txns).Room; got != Dollars(8000) {
		t.Fatalf("2027 room = %v, want $8,000 (only 8,000 left of 40,000)", got)
	}
	txns = append(txns, dep(2027, 8000))
	if got := FHSARoom(2023, 2028, txns).Room; got != 0 {
		t.Fatalf("after $40,000 room should be $0, got %v", got)
	}
}

func TestFHSAWithdrawalDoesNotRestoreRoom(t *testing.T) {
	txns := []Txn{dep(2026, 8000), {Year: 2026, Kind: Withdrawal, Amount: Dollars(8000)}}
	if got := FHSARoom(2026, 2027, txns).Room; got != Dollars(8000) {
		t.Fatalf("room = %v, want $8,000 (no room back)", got)
	}
}

func TestFHSAOverContribution(t *testing.T) {
	if got := FHSARoom(2026, 2026, []Txn{dep(2026, 9000)}).Remaining; got != Dollars(-1000) {
		t.Fatalf("remaining = %v, want -$1,000", got)
	}
}

func TestRRSPNewRoom(t *testing.T) {
	if got := RRSPNewRoom(2026, Dollars(60000)); got != Dollars(10800) {
		t.Fatalf("18%% of 60k = %v, want $10,800", got)
	}
	if got := RRSPNewRoom(2026, Dollars(500000)); got != Dollars(33810) {
		t.Fatalf("high income should hit the 2026 cap, got %v", got)
	}
}

func TestRRSPBufferBeforePenalty(t *testing.T) {
	r := RRSPRoom(2026, Dollars(10000), []Txn{dep(2026, 11500)})
	if r.Remaining != Dollars(-1500) || r.Penalized != 0 {
		t.Fatalf("1,500 over is inside the $2,000 buffer: %+v", r)
	}
	r = RRSPRoom(2026, Dollars(10000), []Txn{dep(2026, 13000)})
	if r.Penalized != Dollars(1000) {
		t.Fatalf("penalized = %v, want $1,000", r.Penalized)
	}
}
