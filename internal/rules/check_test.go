package rules

import "testing"

func TestCheckDepositFits(t *testing.T) {
	r := CheckDeposit("TFSA", Dollars(7000), Dollars(5000))
	if !r.OK || r.RoomAfter != Dollars(2000) || r.Excess != 0 {
		t.Fatalf("got %+v", r)
	}
}

func TestCheckDepositTFSAOverIsPenalized(t *testing.T) {
	// The TD + Wealthsimple story: $2,000 left, trying to deposit $5,000.
	r := CheckDeposit("TFSA", Dollars(2000), Dollars(5000))
	if r.OK || r.Excess != Dollars(3000) || r.MonthlyPenalty != Dollars(30) {
		t.Fatalf("want excess $3,000 and $30/month, got %+v", r)
	}
}

func TestCheckDepositRRSPBuffer(t *testing.T) {
	if r := CheckDeposit("RRSP", Dollars(1000), Dollars(2500)); !r.OK {
		t.Fatalf("$1,500 over is inside the buffer: %+v", r)
	}
	r := CheckDeposit("RRSP", Dollars(1000), Dollars(4000))
	if r.OK || r.Excess != Dollars(1000) {
		t.Fatalf("$3,000 over = $1,000 past the buffer: %+v", r)
	}
}

func TestNextDollarOrder(t *testing.T) {
	order := func(s []Suggestion) (out []string) {
		for _, x := range s {
			out = append(out, x.Account)
		}
		return
	}
	got := order(NextDollar(true, Dollars(45000), 1, 1, 1))
	if want := []string{"FHSA", "TFSA", "RRSP"}; !equal(got, want) {
		t.Errorf("first-home, lower income: %v, want %v", got, want)
	}
	got = order(NextDollar(false, Dollars(120000), 1, 1, 1))
	if want := []string{"RRSP", "TFSA", "FHSA"}; !equal(got, want) {
		t.Errorf("no home plans, high income: %v, want %v", got, want)
	}
	got = order(NextDollar(false, Dollars(120000), 1, 0, 0))
	if want := []string{"TFSA"}; !equal(got, want) {
		t.Errorf("accounts with no room are skipped: %v", got)
	}
}

func equal(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
