package compliance

import "time"

// TDS on salary — Income-tax Act 2025, section 392(1), tax year 2026-27.
// Employer estimates annual income, computes tax at the regime the employee
// opted for (new regime is default) and deducts the balance evenly over the
// remaining months of the tax year.
//
// Rates are the Finance Act rates in force for TY 2026-27 (unchanged from
// FY 2025-26). Kept in a table so the Feb 2027 budget can be dropped in.

type taxSlab struct {
	UpTo int64 // upper bound of taxable income for this slab, 0 = no bound
	Bps  int64
}

type RegimeRules struct {
	StandardDeduction int64
	Slabs             []taxSlab
	RebateIncomeLimit int64 // rebate makes tax nil up to this taxable income
	RebateMax         int64
	MarginalRelief    bool // tax above the limit can't exceed income above the limit
	PTDeductible      bool
	SurchargeCapBps   int64
}

var NewRegime = RegimeRules{
	StandardDeduction: r(75000),
	Slabs: []taxSlab{
		{UpTo: r(400000), Bps: 0},
		{UpTo: r(800000), Bps: 500},
		{UpTo: r(1200000), Bps: 1000},
		{UpTo: r(1600000), Bps: 1500},
		{UpTo: r(2000000), Bps: 2000},
		{UpTo: r(2400000), Bps: 2500},
		{UpTo: 0, Bps: 3000},
	},
	RebateIncomeLimit: r(1200000), RebateMax: r(60000), MarginalRelief: true,
	PTDeductible: false, SurchargeCapBps: 2500,
}

var OldRegime = RegimeRules{
	StandardDeduction: r(50000),
	Slabs: []taxSlab{
		{UpTo: r(250000), Bps: 0},
		{UpTo: r(500000), Bps: 500},
		{UpTo: r(1000000), Bps: 2000},
		{UpTo: 0, Bps: 3000},
	},
	RebateIncomeLimit: r(500000), RebateMax: r(12500), MarginalRelief: false,
	PTDeductible: true, SurchargeCapBps: 3700,
}

const cessBps = 400

// TaxYearStart returns 1 April of the tax year containing d.
func TaxYearStart(d time.Time) time.Time {
	y := d.Year()
	if d.Month() < time.April {
		y--
	}
	return time.Date(y, time.April, 1, 0, 0, 0, 0, time.UTC)
}

// AnnualTax computes tax + surcharge + 4% cess on taxable income (paise).
func AnnualTax(taxable int64, rr RegimeRules) int64 {
	if taxable <= 0 {
		return 0
	}
	slabTax := func(inc int64) int64 {
		var tax, lower int64
		for _, s := range rr.Slabs {
			upper := s.UpTo
			if upper == 0 || inc < upper {
				upper = inc
			}
			if upper > lower {
				tax += (upper - lower) * s.Bps / 10000
			}
			if s.UpTo == 0 || inc <= s.UpTo {
				break
			}
			lower = s.UpTo
		}
		return tax
	}
	tax := slabTax(taxable)
	if taxable <= rr.RebateIncomeLimit {
		reb := min64(tax, rr.RebateMax)
		tax -= reb
	} else if rr.MarginalRelief && tax > taxable-rr.RebateIncomeLimit {
		tax = taxable - rr.RebateIncomeLimit
	}
	// Surcharge (marginal relief on surcharge omitted — rare for F&B payroll).
	var sBps int64
	switch {
	case taxable > r(50000000):
		sBps = 3700
	case taxable > r(20000000):
		sBps = 2500
	case taxable > r(10000000):
		sBps = 1500
	case taxable > r(5000000):
		sBps = 1000
	}
	if sBps > rr.SurchargeCapBps {
		sBps = rr.SurchargeCapBps
	}
	tax += tax * sBps / 10000
	tax += tax * cessBps / 10000
	return roundRupee(tax)
}

type TDSInput struct {
	Period            time.Time // month being processed
	Regime            string    // "new" | "old"
	GrossYTD          int64     // taxable gross paid earlier this tax year
	GrossThisMonth    int64     // taxable gross this month
	ProjectedMonthly  int64     // expected taxable gross for each remaining month
	PTYTDAndThisMonth int64     // PT paid so far incl. this month (old regime only)
	ProjectedPT       int64     // PT expected for remaining months
	EmployeePFAnnual  int64     // old regime 80C (with other declared deductions)
	OtherDeductions   int64     // old regime declared deductions (80C cap applied here)
	TDSDeductedYTD    int64
}

type TDSResult struct {
	ProjectedAnnualGross int64 `json:"projected_annual_gross"`
	TaxableIncome        int64 `json:"taxable_income"`
	AnnualTax            int64 `json:"annual_tax"`
	ThisMonth            int64 `json:"this_month"`
}

func ComputeTDS(in TDSInput) TDSResult {
	rr := NewRegime
	if in.Regime == "old" {
		rr = OldRegime
	}
	start := TaxYearStart(in.Period)
	monthIdx := monthsBetween(start, in.Period) // 0 for April
	remainingAfter := int64(11 - monthIdx)
	annualGross := in.GrossYTD + in.GrossThisMonth + in.ProjectedMonthly*remainingAfter
	taxable := annualGross - rr.StandardDeduction
	if rr.PTDeductible {
		taxable -= in.PTYTDAndThisMonth + in.ProjectedPT
		ded := in.EmployeePFAnnual + in.OtherDeductions
		if ded > r(150000) {
			ded = r(150000) // s.80C-equivalent cap; other sections to be added
		}
		taxable -= ded
	}
	if taxable < 0 {
		taxable = 0
	}
	taxable = (taxable / 1000) * 1000 // round down to nearest ₹10
	tax := AnnualTax(taxable, rr)
	bal := tax - in.TDSDeductedYTD
	if bal < 0 {
		bal = 0
	}
	month := roundRupee(bal / (remainingAfter + 1))
	return TDSResult{ProjectedAnnualGross: annualGross, TaxableIncome: taxable, AnnualTax: tax, ThisMonth: month}
}

func monthsBetween(a, b time.Time) int {
	return (b.Year()-a.Year())*12 + int(b.Month()) - int(a.Month())
}
