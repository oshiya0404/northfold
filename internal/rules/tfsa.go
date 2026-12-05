package rules

// TFSA dollar limits set by the CRA, by year.
// Source: canada.ca, "MP, DB, RRSP, DPSP, ALDA, TFSA limits".
var tfsaLimits = map[int]int64{
	2009: 5000, 2010: 5000, 2011: 5000, 2012: 5000,
	2013: 5500, 2014: 5500,
	2015: 10000,
	2016: 5500, 2017: 5500, 2018: 5500,
	2019: 6000, 2020: 6000, 2021: 6000, 2022: 6000,
	2023: 6500,
	2024: 7000, 2025: 7000, 2026: 7000,
}

// TFSALimit returns the new room the CRA adds for a year.
// For a future year not announced yet, we assume the latest known limit.
func TFSALimit(year int) Cents {
	if v, ok := tfsaLimits[year]; ok {
		return Dollars(v)
	}
	latest := 2009
	for y := range tfsaLimits {
		if y > latest {
			latest = y
		}
	}
	if year > latest {
		return Dollars(tfsaLimits[latest])
	}
	return 0 // before 2009: TFSAs didn't exist
}

// TFSAResult explains how the room was worked out, so the UI can show it.
type TFSAResult struct {
	Year            int   `json:"year"`
	TotalLimits     Cents `json:"totalLimits"`     // every yearly limit you've been eligible for
	Contributions   Cents `json:"contributions"`   // all deposits, at every institution
	WithdrawalsBack Cents `json:"withdrawalsBack"` // withdrawals from past years, added back as room
	Room            Cents `json:"room"`            // what you can still deposit this year (negative = over)
}

// TFSARoom calculates available TFSA room for `year`.
//
// CRA rules used:
//   - You get room every year from the year you turn 18 (or 2009, if later).
//   - Every deposit uses room, at any bank.
//   - A withdrawal gives the room back, but only on January 1 of NEXT year.
//     Withdrawing and re-depositing in the same year is the classic way
//     people over-contribute by accident.
//
// Simplifications: assumes you've been a Canadian resident the whole time,
// and that moves between TFSAs were direct transfers (not entered here).
func TFSARoom(birthYear, year int, txns []Txn) TFSAResult {
	r := TFSAResult{Year: year}
	start := birthYear + 18
	if start < 2009 {
		start = 2009
	}
	for y := start; y <= year; y++ {
		r.TotalLimits += TFSALimit(y)
	}
	for _, t := range txns {
		if t.Year < start || t.Year > year {
			continue
		}
		switch {
		case t.Kind == Deposit:
			r.Contributions += t.Amount
		case t.Kind == Withdrawal && t.Year < year:
			r.WithdrawalsBack += t.Amount
		}
	}
	r.Room = r.TotalLimits - r.Contributions + r.WithdrawalsBack
	return r
}
