package rules

import "fmt"

// CheckResult answers "what happens if I deposit this?" BEFORE you do it.
type CheckResult struct {
	OK             bool   `json:"ok"`
	RoomBefore     Cents  `json:"roomBefore"`
	RoomAfter      Cents  `json:"roomAfter"`
	Excess         Cents  `json:"excess"`         // amount the CRA would tax
	MonthlyPenalty Cents  `json:"monthlyPenalty"` // 1% of the excess, every month it stays in
	Message        string `json:"message"`
}

// CheckDeposit tells you whether a deposit fits in the room you have left.
// TFSA and FHSA: anything over is taxed at 1% a month.
// RRSP: you get a $2,000 buffer; only the amount beyond it is taxed.
func CheckDeposit(accountType string, roomBefore, amount Cents) CheckResult {
	r := CheckResult{RoomBefore: roomBefore, RoomAfter: roomBefore - amount}
	over := -r.RoomAfter
	buffer := Cents(0)
	if accountType == "RRSP" {
		buffer = RRSPBuffer
	}
	if over > buffer {
		r.Excess = over - buffer
	}
	r.MonthlyPenalty = r.Excess / 100
	r.OK = r.Excess == 0

	switch {
	case r.RoomAfter >= 0:
		r.Message = fmt.Sprintf("Fits. You'll still have %v of %s room.", r.RoomAfter, accountType)
	case r.OK:
		r.Message = fmt.Sprintf("You'd be %v over, but inside the RRSP's $2,000 buffer, so no penalty.", over)
	default:
		most := roomBefore + buffer
		if most < 0 {
			most = 0
		}
		r.Message = fmt.Sprintf("Stop: this puts %v over the limit, costing about %v a month in CRA tax. Deposit at most %v.",
			r.Excess, r.MonthlyPenalty, most)
	}
	return r
}

// Suggestion is one ranked place to put your next dollar.
type Suggestion struct {
	Account string `json:"account"`
	Room    Cents  `json:"room"`
	Reason  string `json:"reason"`
}

// RRSPIncomeThreshold is a rough rule of thumb: below this income an RRSP
// deduction saves relatively little tax, so the TFSA usually comes first.
var RRSPIncomeThreshold = Dollars(60000)

// NextDollar ranks TFSA / FHSA / RRSP for your next deposit. It's a simple,
// explainable rule of thumb, not financial advice.
func NextDollar(firstHome bool, income, tfsaRoom, fhsaRoom, rrspRoom Cents) []Suggestion {
	var out []Suggestion
	add := func(acct string, room Cents, why string) {
		if room > 0 {
			out = append(out, Suggestion{acct, room, why})
		}
	}
	if firstHome {
		add("FHSA", fhsaRoom, "Saving for a first home: you get a tax deduction now AND tax-free withdrawal for the purchase.")
	}
	if income >= RRSPIncomeThreshold {
		add("RRSP", rrspRoom, "Your income is high enough that the RRSP tax deduction is worth a lot today.")
		add("TFSA", tfsaRoom, "Tax-free growth, and you can withdraw any time for any reason.")
	} else {
		add("TFSA", tfsaRoom, "At your income the RRSP deduction is small; the TFSA's flexible tax-free growth comes first.")
		add("RRSP", rrspRoom, "Unused RRSP room carries forward, so it's worth more later when your income is higher.")
	}
	if !firstHome {
		add("FHSA", fhsaRoom, "Only useful if you might buy a first home; otherwise it can be moved to an RRSP later.")
	}
	return out
}
