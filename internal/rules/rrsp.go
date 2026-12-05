package rules

// RRSP dollar limits (canada.ca). Your personal limit is the LOWER of this
// and 18% of last year's earned income, plus unused room from past years.
var rrspDollarLimits = map[int]int64{
	2024: 31560, 2025: 32490, 2026: 33810, 2027: 35390,
}

// RRSPBuffer is how much you can be over before the CRA charges 1% a month.
var RRSPBuffer = Dollars(2000)

// RRSPNewRoom estimates the new room you earn for `year` from last year's
// earned income: min(18% of income, the year's dollar limit).
func RRSPNewRoom(year int, lastYearIncome Cents) Cents {
	room := lastYearIncome * 18 / 100
	if cap, ok := rrspDollarLimits[year]; ok && room > Dollars(cap) {
		room = Dollars(cap)
	}
	return room
}

// RRSPResult explains the RRSP room for one year.
type RRSPResult struct {
	Year          int   `json:"year"`
	LimitFromNOA  Cents `json:"limitFromNOA"`  // deduction limit printed on your Notice of Assessment
	Contributions Cents `json:"contributions"` // RRSP deposits this year, at every institution
	Remaining     Cents `json:"remaining"`     // negative = over the limit
	Penalized     Cents `json:"penalized"`     // amount over limit AND over the $2,000 buffer
}

// RRSPRoom uses the deduction limit from your latest Notice of Assessment.
// Rebuilding it from scratch needs your whole income and pension history,
// so we take the CRA's own number and track deposits against it.
func RRSPRoom(year int, limitFromNOA Cents, txns []Txn) RRSPResult {
	r := RRSPResult{Year: year, LimitFromNOA: limitFromNOA}
	for _, t := range txns {
		if t.Year == year && t.Kind == Deposit {
			r.Contributions += t.Amount
		}
	}
	r.Remaining = limitFromNOA - r.Contributions
	if over := -r.Remaining - RRSPBuffer; over > 0 {
		r.Penalized = over
	}
	return r
}
