package compliance

import "time"

// ---------------------------------------------------------------------------
// Code on Wages 2019 — uniform definition of "wages" (in force 21 Nov 2025).
// Basic + DA + retaining allowance must be at least 50% of total remuneration;
// excluded allowances above 50% are added back to wages.
// ---------------------------------------------------------------------------

// StatutoryWages returns the "wages" figure used for PF and gratuity.
// wageComponents = Basic+DA+RA actually paid; totalRemuneration = all earnings
// that count as remuneration for the 50% test (excludes OT, bonus,
// service charge share and reimbursements, which the code keeps out).
func StatutoryWages(wageComponents, totalRemuneration int64) int64 {
	half := totalRemuneration / 2
	if wageComponents < half {
		return half
	}
	return wageComponents
}

// ---------------------------------------------------------------------------
// EPF / EPS / EDLI
// ---------------------------------------------------------------------------

type PFInput struct {
	PeriodStart, PeriodEnd time.Time
	Wages                  int64 // statutory wages for the full period (after proration for attendance)
	OnActualWages          bool  // employee/employer contribute above the ceiling
	EPSEligible            bool
	DOB                    time.Time // zero if unknown; EPS stops at 58
}

type PFResult struct {
	PFWages      int64 `json:"pf_wages"`
	EPSWages     int64 `json:"eps_wages"`
	EDLIWages    int64 `json:"edli_wages"`
	Employee     int64 `json:"employee"`
	EmployerEPF  int64 `json:"employer_epf"`
	EmployerEPS  int64 `json:"employer_eps"`
	EmployerEDLI int64 `json:"employer_edli"`
	AdminCharges int64 `json:"admin_charges"`
}

func ComputePF(in PFInput) PFResult {
	segs := PFSegments(in.PeriodStart, in.PeriodEnd)
	totalDays := int64(in.PeriodEnd.Sub(in.PeriodStart).Hours()/24) + 1
	var r PFResult
	var empRate, epsRate, edliRate, adminRate int64
	epsAllowed := in.EPSEligible && !(!in.DOB.IsZero() && !in.DOB.AddDate(58, 0, 0).After(in.PeriodStart))
	for _, s := range segs {
		d := int64(s.Days)
		segWage := in.Wages * d / totalDays
		pfCap := s.Rules.WageCeiling * d / totalDays
		pfw := segWage
		if !in.OnActualWages && pfw > pfCap {
			pfw = pfCap
		}
		r.PFWages += pfw
		if epsAllowed {
			r.EPSWages += min64(segWage, s.Rules.EPSCeiling*d/totalDays)
		}
		r.EDLIWages += min64(segWage, s.Rules.EDLICeiling*d/totalDays)
		empRate, epsRate, edliRate, adminRate = s.Rules.EmployeeRateBps, s.Rules.EPSRateBps, s.Rules.EDLIRateBps, s.Rules.AdminRateBps
	}
	r.Employee = pctRoundRupee(r.PFWages, empRate)
	r.EmployerEPS = pctRoundRupee(r.EPSWages, epsRate)
	r.EmployerEPF = r.Employee - r.EmployerEPS // employer matches 12%; balance after EPS goes to EPF
	if r.EmployerEPF < 0 {
		r.EmployerEPF = 0
	}
	r.EmployerEDLI = pctRoundRupee(r.EDLIWages, edliRate)
	r.AdminCharges = pctRoundRupee(r.PFWages, adminRate)
	return r
}

// ---------------------------------------------------------------------------
// ESI
// ---------------------------------------------------------------------------

type ESIInput struct {
	PeriodStart      time.Time
	FixedGross       int64 // monthly gross excl. OT — used for the eligibility test
	ContributionBase int64 // wages paid in the period incl. OT
	PayableDays      float64
	IsPwD            bool
	// ContinuingPeriod: employee was covered at the start of the current
	// contribution period (Apr–Sep / Oct–Mar) and stays covered till its end
	// even if wages cross the ceiling mid-period.
	ContinuingPeriod bool
}

type ESIResult struct {
	Covered  bool  `json:"covered"`
	Wages    int64 `json:"esi_wages"`
	Employee int64 `json:"employee"`
	Employer int64 `json:"employer"`
}

func ComputeESI(in ESIInput) ESIResult {
	rules := ESIAt(in.PeriodStart)
	ceiling := rules.WageCeiling
	if in.IsPwD {
		ceiling = rules.PwDWageCeiling
	}
	if in.FixedGross > ceiling && !in.ContinuingPeriod {
		return ESIResult{}
	}
	r := ESIResult{Covered: true, Wages: in.ContributionBase}
	r.Employer = ceilRupee(in.ContributionBase * rules.EmployerRateBps / 10000)
	avgDaily := int64(0)
	if in.PayableDays > 0 {
		avgDaily = int64(float64(in.ContributionBase) / in.PayableDays)
	}
	if avgDaily > rules.EmployeeExemptDaily {
		r.Employee = ceilRupee(in.ContributionBase * rules.EmployeeRateBps / 10000)
	}
	return r
}

func min64(a, b int64) int64 {
	if a < b {
		return a
	}
	return b
}
