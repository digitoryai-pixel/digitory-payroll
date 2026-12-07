package compliance

import "time"

// Professional Tax — state levy on the employee, deducted by the employer of
// the place of work. Slabs are monthly gross unless the state is half-yearly.
//
// SEEDED TABLE: verify against the state notification before go-live. States
// not listed (e.g. DL, HR, RJ, UP) do not levy PT on salaries.

type PTSlab struct {
	UpTo      int64 // inclusive upper bound of gross (paise); 0 = no upper bound
	Amount    int64 // monthly deduction (paise)
	FebAmount int64 // if set, used in February (annual cap top-up), else Amount
}

type PTState struct {
	Code         string
	Name         string
	HalfYearly   bool         // Tamil Nadu style: deduct in DeductMonths on half-year gross
	DeductMonths []time.Month // for half-yearly states
	Slabs        []PTSlab     // default / male slabs
	FemaleSlabs  []PTSlab     // optional gender-specific slabs (Maharashtra)
}

var r = Rupees

var PTStates = map[string]PTState{
	"KA": {Code: "KA", Name: "Karnataka", Slabs: []PTSlab{
		{UpTo: r(24999), Amount: 0},
		{UpTo: 0, Amount: r(200)},
	}},
	"MH": {Code: "MH", Name: "Maharashtra",
		Slabs: []PTSlab{
			{UpTo: r(7500), Amount: 0},
			{UpTo: r(10000), Amount: r(175)},
			{UpTo: 0, Amount: r(200), FebAmount: r(300)},
		},
		FemaleSlabs: []PTSlab{
			{UpTo: r(25000), Amount: 0},
			{UpTo: 0, Amount: r(200), FebAmount: r(300)},
		}},
	"TG": {Code: "TG", Name: "Telangana", Slabs: []PTSlab{
		{UpTo: r(15000), Amount: 0},
		{UpTo: r(20000), Amount: r(150)},
		{UpTo: 0, Amount: r(200)},
	}},
	"AP": {Code: "AP", Name: "Andhra Pradesh", Slabs: []PTSlab{
		{UpTo: r(15000), Amount: 0},
		{UpTo: r(20000), Amount: r(150)},
		{UpTo: 0, Amount: r(200)},
	}},
	"WB": {Code: "WB", Name: "West Bengal", Slabs: []PTSlab{
		{UpTo: r(10000), Amount: 0},
		{UpTo: r(15000), Amount: r(110)},
		{UpTo: r(25000), Amount: r(130)},
		{UpTo: r(40000), Amount: r(150)},
		{UpTo: 0, Amount: r(200)},
	}},
	"GJ": {Code: "GJ", Name: "Gujarat", Slabs: []PTSlab{
		{UpTo: r(11999), Amount: 0},
		{UpTo: 0, Amount: r(200)},
	}},
	// Tamil Nadu: half-yearly gross slabs, deducted in September and March.
	"TN": {Code: "TN", Name: "Tamil Nadu", HalfYearly: true,
		DeductMonths: []time.Month{time.September, time.March},
		Slabs: []PTSlab{
			{UpTo: r(21000), Amount: 0},
			{UpTo: r(30000), Amount: r(135)},
			{UpTo: r(45000), Amount: r(315)},
			{UpTo: r(60000), Amount: r(690)},
			{UpTo: r(75000), Amount: r(1025)},
			{UpTo: 0, Amount: r(1250)},
		}},
}

type PTInput struct {
	State         string
	Period        time.Time // any date in the month
	Gender        string    // "M","F","O"
	MonthlyGross  int64
	HalfYearGross int64 // only for half-yearly states; caller projects if unknown
}

// ComputePT returns the PT deduction for the month (paise).
func ComputePT(in PTInput) int64 {
	st, ok := PTStates[in.State]
	if !ok {
		return 0
	}
	slabs := st.Slabs
	if in.Gender == "F" && st.FemaleSlabs != nil {
		slabs = st.FemaleSlabs
	}
	base := in.MonthlyGross
	if st.HalfYearly {
		due := false
		for _, m := range st.DeductMonths {
			if in.Period.Month() == m {
				due = true
			}
		}
		if !due {
			return 0
		}
		base = in.HalfYearGross
		if base == 0 {
			base = in.MonthlyGross * 6
		}
	}
	for _, s := range slabs {
		if s.UpTo == 0 || base <= s.UpTo {
			if in.Period.Month() == time.February && s.FebAmount > 0 {
				return s.FebAmount
			}
			return s.Amount
		}
	}
	return 0
}

// ---------------------------------------------------------------------------
// Labour Welfare Fund — seeded for the states where Digitory customers run
// most outlets. VERIFY amounts with the state board before go-live.
// ---------------------------------------------------------------------------

type LWFRule struct {
	Months   []time.Month
	Employee int64
	Employer int64
}

var LWFStates = map[string]LWFRule{
	"KA": {Months: []time.Month{time.December}, Employee: r(50), Employer: r(100)},
	"MH": {Months: []time.Month{time.June, time.December}, Employee: r(25), Employer: r(75)},
}

// ComputeLWF returns (employee, employer) contributions for the month.
func ComputeLWF(state string, period time.Time) (int64, int64) {
	rule, ok := LWFStates[state]
	if !ok {
		return 0, 0
	}
	for _, m := range rule.Months {
		if period.Month() == m {
			return rule.Employee, rule.Employer
		}
	}
	return 0, 0
}
