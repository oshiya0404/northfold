package rules

import (
	"math/rand/v2"
	"testing"
)

// These tests check the CRA rules two ways, on thousands of random
// histories instead of a few hand-written examples:
//
//  1. ORACLE: a second, deliberately simple TFSA calculator that works
//     like the CRA's own worksheet (carry the room forward one year at a
//     time) must always agree with the real one (which adds everything up
//     in one go). Two different methods agreeing is strong evidence both
//     are right.
//  2. PROPERTIES: rules that must hold for ANY history, e.g. "the order
//     you enter deposits in can't change your room" or "you can never put
//     more than $40,000 into an FHSA".
//
// Every random history comes from a fixed seed, so a failure prints the
// case number and can be replayed exactly.

const cases = 10_000

// randomHistory makes up to 30 deposits and withdrawals between 2005 and
// 2030 (including years before TFSAs existed and before age 18, which must
// be ignored), each up to $20,000 to the cent.
func randomHistory(rng *rand.Rand) []Txn {
	txns := make([]Txn, rng.IntN(31))
	for i := range txns {
		kind := Deposit
		if rng.IntN(4) == 0 {
			kind = Withdrawal
		}
		txns[i] = Txn{Year: 2005 + rng.IntN(26), Kind: kind, Amount: Cents(1 + rng.Int64N(20_000_00))}
	}
	return txns
}

func randomPerson(rng *rand.Rand) (birthYear, year int) {
	return 1960 + rng.IntN(55), 2009 + rng.IntN(20) // born 1960–2014, asking about 2009–2028
}

// tfsaOracle is the CRA worksheet method: start each year with last
// year's unused room, add this year's limit and last year's withdrawals,
// subtract this year's deposits.
func tfsaOracle(birthYear, year int, txns []Txn) Cents {
	first := max(birthYear+18, 2009)
	deposits, withdrawals := map[int]Cents{}, map[int]Cents{}
	for _, t := range txns {
		if t.Kind == Deposit {
			deposits[t.Year] += t.Amount
		} else {
			withdrawals[t.Year] += t.Amount
		}
	}
	room := Cents(0)
	for y := first; y <= year; y++ {
		room += TFSALimit(y)
		if y > first {
			room += withdrawals[y-1] // last year's withdrawals come back on Jan 1
		}
		room -= deposits[y]
	}
	return room
}

func TestTFSAMatchesOracle(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2))
	for i := range cases {
		birth, year := randomPerson(rng)
		txns := randomHistory(rng)
		if got, want := TFSARoom(birth, year, txns).Room, tfsaOracle(birth, year, txns); got != want {
			t.Fatalf("case %d: born %d, year %d: TFSARoom = %v, oracle = %v\nhistory: %+v", i, birth, year, got, want, txns)
		}
	}
}

func TestTFSAProperties(t *testing.T) {
	rng := rand.New(rand.NewPCG(3, 4))
	for i := range cases {
		birth, year := randomPerson(rng)
		txns := randomHistory(rng)
		room := TFSARoom(birth, year, txns).Room

		// The order transactions are entered in doesn't matter.
		shuffled := append([]Txn(nil), txns...)
		rng.Shuffle(len(shuffled), func(a, b int) { shuffled[a], shuffled[b] = shuffled[b], shuffled[a] })
		if r := TFSARoom(birth, year, shuffled).Room; r != room {
			t.Fatalf("case %d: reordering changed room %v -> %v", i, room, r)
		}

		// Splitting deposits across several banks doesn't matter: this is
		// the whole point of the app. $5,000 at one bank = $2,000 + $3,000
		// at two banks.
		var split []Txn
		for _, tx := range txns {
			if tx.Amount > 1 && rng.IntN(2) == 0 {
				part := Cents(1 + rng.Int64N(int64(tx.Amount-1)))
				split = append(split, Txn{tx.Year, tx.Kind, part}, Txn{tx.Year, tx.Kind, tx.Amount - part})
			} else {
				split = append(split, tx)
			}
		}
		if r := TFSARoom(birth, year, split).Room; r != room {
			t.Fatalf("case %d: splitting deposits across banks changed room %v -> %v", i, room, r)
		}

		first := max(birth+18, 2009)
		if year < first {
			continue // not eligible yet: nothing below applies
		}
		// A deposit this year lowers this year's room by exactly that much.
		extra := Cents(1 + rng.Int64N(10_000_00))
		if r := TFSARoom(birth, year, append(txns, Txn{year, Deposit, extra})).Room; r != room-extra {
			t.Fatalf("case %d: depositing %v changed room %v -> %v", i, extra, room, r)
		}
		// A withdrawal this year does NOT give room back this year (the
		// classic over-contribution trap)...
		if r := TFSARoom(birth, year, append(txns, Txn{year, Withdrawal, extra})).Room; r != room {
			t.Fatalf("case %d: same-year withdrawal changed room %v -> %v", i, room, r)
		}
		// ...but adds exactly that much on January 1 of next year.
		next := TFSARoom(birth, year+1, txns).Room
		if r := TFSARoom(birth, year+1, append(txns, Txn{year, Withdrawal, extra})).Room; r != next+extra {
			t.Fatalf("case %d: withdrawal of %v should add exactly that next year: %v -> %v", i, extra, next, r)
		}
	}
}

// The CRA's published total: someone 18 or older in 2009 who never
// contributed has $109,000 of room in 2026.
func TestTFSAPublishedTotal(t *testing.T) {
	if r := TFSARoom(1990, 2026, nil).Room; r != Dollars(109_000) {
		t.Fatalf("2026 room = %v, want $109,000", r)
	}
}

func TestFHSAProperties(t *testing.T) {
	rng := rand.New(rand.NewPCG(5, 6))
	for i := range cases {
		opened := 2023 + rng.IntN(6)
		year := opened + rng.IntN(10)
		txns := randomHistory(rng)
		r := FHSARoom(opened, year, txns)

		// Room is never negative, never more than $8,000 + $8,000 carried
		// in, and never more than what's left of the $40,000 lifetime limit.
		if r.Room < 0 || r.Room > FHSAAnnualLimit+FHSAMaxCarry || r.Room > max(0, FHSALifetimeLimit-r.LifetimeUsed) {
			t.Fatalf("case %d: impossible room %+v", i, r)
		}
		if r.CarryForward < 0 || r.CarryForward > FHSAMaxCarry {
			t.Fatalf("case %d: carry-forward out of range %+v", i, r)
		}
		// Withdrawals never give FHSA room back.
		var noWithdrawals []Txn
		for _, tx := range txns {
			if tx.Kind == Deposit {
				noWithdrawals = append(noWithdrawals, tx)
			}
		}
		if r2 := FHSARoom(opened, year, noWithdrawals); r2 != r {
			t.Fatalf("case %d: withdrawals changed FHSA room %+v -> %+v", i, r, r2)
		}
		// Depositing more in an earlier year can never give you MORE room now.
		if year > opened {
			past := opened + rng.IntN(year-opened)
			more := FHSARoom(opened, year, append(txns, Txn{past, Deposit, Cents(1 + rng.Int64N(10_000_00))}))
			if more.Room > r.Room {
				t.Fatalf("case %d: an extra deposit in %d increased room %v -> %v", i, past, r.Room, more.Room)
			}
		}
	}
}

// Someone who always deposits exactly their room hits the $40,000 lifetime
// limit and can't go past it, no matter how many years they keep going.
func TestFHSAMaxingOutStopsAt40000(t *testing.T) {
	var txns []Txn
	var total Cents
	for year := 2025; year < 2040; year++ {
		room := FHSARoom(2025, year, txns).Room
		txns = append(txns, Txn{year, Deposit, room})
		total += room
	}
	if total != FHSALifetimeLimit {
		t.Fatalf("maxing out every year deposited %v in total, want exactly $40,000", total)
	}
}

func TestCheckDepositProperties(t *testing.T) {
	rng := rand.New(rand.NewPCG(7, 8))
	for i := range cases {
		acct := []string{"TFSA", "FHSA", "RRSP"}[rng.IntN(3)]
		room := Cents(rng.Int64N(40_000_00)) - 10_000_00 // sometimes already over
		amount := Cents(1 + rng.Int64N(30_000_00))
		r := CheckDeposit(acct, room, amount)

		buffer := Cents(0)
		if acct == "RRSP" {
			buffer = RRSPBuffer
		}
		if want := amount <= room+buffer; r.OK != want {
			t.Fatalf("case %d: %s room %v, deposit %v: OK = %v, want %v", i, acct, room, amount, r.OK, want)
		}
		if r.RoomAfter != room-amount || r.MonthlyPenalty != r.Excess/100 || (r.OK != (r.Excess == 0)) {
			t.Fatalf("case %d: inconsistent result %+v", i, r)
		}
	}
}

// FuzzTFSAMatchesOracle lets Go's fuzzer invent histories to try to make
// the two calculators disagree. `go test` runs the seed cases below;
// `go test -fuzz=FuzzTFSA ./internal/rules` keeps generating new ones.
func FuzzTFSAMatchesOracle(f *testing.F) {
	f.Add(1990, 2026, []byte{0, 1, 2, 3, 4, 5, 6, 7, 8, 9})
	f.Add(2008, 2026, []byte{255, 255, 255, 0, 0, 0})
	f.Add(1970, 2009, []byte{})
	f.Fuzz(func(t *testing.T, birth, year int, data []byte) {
		if birth < 1900 || birth > 2030 || year < 2000 || year > 2100 {
			t.Skip()
		}
		// Every 4 bytes become one transaction: year, kind, and an amount.
		var txns []Txn
		for len(data) >= 4 {
			kind := Deposit
			if data[1]%4 == 0 {
				kind = Withdrawal
			}
			txns = append(txns, Txn{Year: 2005 + int(data[0])%30, Kind: kind, Amount: Cents(int(data[2])<<8|int(data[3])) * 100})
			data = data[4:]
		}
		if got, want := TFSARoom(birth, year, txns).Room, tfsaOracle(birth, year, txns); got != want {
			t.Fatalf("born %d year %d: TFSARoom %v, oracle %v, history %+v", birth, year, got, want, txns)
		}
	})
}
