package rules

// FHSA limits (canada.ca, "Participating in your FHSAs").
var (
	FHSAAnnualLimit   = Dollars(8000)
	FHSALifetimeLimit = Dollars(40000)
	FHSAMaxCarry      = Dollars(8000) // at most $8,000 of unused room rolls into next year
)

// FHSAResult explains the FHSA room for one year.
type FHSAResult struct {
	Year          int   `json:"year"`
	CarryForward  Cents `json:"carryForward"`  // unused room brought in from last year (max $8,000)
	LifetimeUsed  Cents `json:"lifetimeUsed"`  // contributions in all years before this one
	Room          Cents `json:"room"`          // participation room for this year
	Contributions Cents `json:"contributions"` // contributions made this year
	Remaining     Cents `json:"remaining"`     // Room - Contributions (negative = over)
}

// FHSARoom calculates FHSA room for `year`, given the year you opened your
// first FHSA. FHSAs started in 2023.
//
// CRA rules used:
//   - Room starts the year you open your first FHSA: $8,000.
//   - Each later year: $8,000 + unused room from last year (capped at $8,000).
//   - Never more than $40,000 in total, ever.
//   - Unlike a TFSA, withdrawals do NOT give room back.
func FHSARoom(openedYear, year int, txns []Txn) FHSAResult {
	r := FHSAResult{Year: year}
	if openedYear < 2023 {
		openedYear = 2023
	}
	if year < openedYear {
		return r
	}
	byYear := map[int]Cents{}
	for _, t := range txns {
		if t.Kind == Deposit {
			byYear[t.Year] += t.Amount
		}
	}

	var carry, lifetime Cents
	for y := openedYear; y <= year; y++ {
		room := FHSAAnnualLimit + carry
		if left := FHSALifetimeLimit - lifetime; room > left {
			room = left
		}
		if room < 0 {
			room = 0
		}
		used := byYear[y]
		if y == year {
			r.CarryForward, r.LifetimeUsed = carry, lifetime
			r.Room, r.Contributions, r.Remaining = room, used, room-used
			break
		}
		unused := room - used
		carry = min(max(unused, 0), FHSAMaxCarry)
		lifetime += used
	}
	return r
}
