package compliance

import (
	"testing"
	"time"
)

func d(y int, m time.Month, day int) time.Time { return time.Date(y, m, day, 0, 0, 0, 0, time.UTC) }

func eq(t *testing.T, name string, got, want int64) {
	t.Helper()
	if got != want {
		t.Errorf("%s: got ₹%.2f want ₹%.2f", name, float64(got)/100, float64(want)/100)
	}
}

func TestStatutoryWages50PercentRule(t *testing.T) {
	eq(t, "basic below half", StatutoryWages(r(8000), r(20000)), r(10000))
	eq(t, "basic above half", StatutoryWages(r(12000), r(20000)), r(12000))
}

func TestPFAfterCeilingChange(t *testing.T) {
	res := ComputePF(PFInput{PeriodStart: d(2026, 10, 1), PeriodEnd: d(2026, 10, 31), Wages: r(20000), EPSEligible: true})
	eq(t, "pf wages", res.PFWages, r(20000))
	eq(t, "employee", res.Employee, r(2400))
	eq(t, "eps", res.EmployerEPS, r(1666))
	eq(t, "epf", res.EmployerEPF, r(734))
	eq(t, "edli", res.EmployerEDLI, r(100))

	capped := ComputePF(PFInput{PeriodStart: d(2026, 11, 1), PeriodEnd: d(2026, 11, 30), Wages: r(40000), EPSEligible: true})
	eq(t, "capped employee", capped.Employee, r(3000))
	eq(t, "capped eps", capped.EmployerEPS, r(2083))

	actual := ComputePF(PFInput{PeriodStart: d(2026, 11, 1), PeriodEnd: d(2026, 11, 30), Wages: r(40000), OnActualWages: true, EPSEligible: true})
	eq(t, "on actual employee", actual.Employee, r(4800))
}

func TestPFBeforeCeilingChange(t *testing.T) {
	res := ComputePF(PFInput{PeriodStart: d(2026, 8, 1), PeriodEnd: d(2026, 8, 31), Wages: r(20000), EPSEligible: true})
	eq(t, "aug employee capped at 15k", res.Employee, r(1800))
	eq(t, "aug eps", res.EmployerEPS, r(1250))
}

func TestPFSeptember2026Split(t *testing.T) {
	// 1–16 Sep at ₹15k ceiling, 17–30 Sep at ₹25k ceiling, prorated by days.
	res := ComputePF(PFInput{PeriodStart: d(2026, 9, 1), PeriodEnd: d(2026, 9, 30), Wages: r(30000), EPSEligible: true})
	// 15000*16/30 = 8000 ; 25000*14/30 = 11666.66
	if res.PFWages != 1966666 {
		t.Fatalf("split pf wages: got %d", res.PFWages)
	}
	eq(t, "split employee", res.Employee, r(2360))
}

func TestPFNoEPSAfter58(t *testing.T) {
	res := ComputePF(PFInput{PeriodStart: d(2026, 10, 1), PeriodEnd: d(2026, 10, 31), Wages: r(20000), EPSEligible: true, DOB: d(1960, 1, 1)})
	eq(t, "eps", res.EmployerEPS, 0)
	eq(t, "epf takes full 12%", res.EmployerEPF, r(2400))
}

func TestESI(t *testing.T) {
	res := ComputeESI(ESIInput{PeriodStart: d(2026, 10, 1), FixedGross: r(18000), ContributionBase: r(18000), PayableDays: 31})
	eq(t, "employee", res.Employee, r(135))
	eq(t, "employer", res.Employer, r(585))

	ot := ComputeESI(ESIInput{PeriodStart: d(2026, 10, 1), FixedGross: r(15000), ContributionBase: r(15500), PayableDays: 31})
	eq(t, "rounded up", ot.Employee, r(117))

	out := ComputeESI(ESIInput{PeriodStart: d(2026, 10, 1), FixedGross: r(22000), ContributionBase: r(22000), PayableDays: 31})
	if out.Covered {
		t.Error("above ceiling should not be covered")
	}
	cont := ComputeESI(ESIInput{PeriodStart: d(2026, 10, 1), FixedGross: r(22000), ContributionBase: r(22000), PayableDays: 31, ContinuingPeriod: true})
	if !cont.Covered {
		t.Error("continuing contribution period should stay covered")
	}
	low := ComputeESI(ESIInput{PeriodStart: d(2026, 10, 1), FixedGross: r(5000), ContributionBase: r(5000), PayableDays: 30})
	eq(t, "exempt employee share", low.Employee, 0)
	eq(t, "employer still pays", low.Employer, r(163))
}

func TestPT(t *testing.T) {
	eq(t, "KA 25k", ComputePT(PTInput{State: "KA", Period: d(2026, 10, 1), MonthlyGross: r(25000)}), r(200))
	eq(t, "KA below", ComputePT(PTInput{State: "KA", Period: d(2026, 10, 1), MonthlyGross: r(24999)}), 0)
	eq(t, "MH female 20k", ComputePT(PTInput{State: "MH", Period: d(2026, 10, 1), Gender: "F", MonthlyGross: r(20000)}), 0)
	eq(t, "MH Feb", ComputePT(PTInput{State: "MH", Period: d(2027, 2, 1), Gender: "M", MonthlyGross: r(30000)}), r(300))
	eq(t, "TN Sep", ComputePT(PTInput{State: "TN", Period: d(2026, 9, 1), MonthlyGross: r(6000)}), r(315))
	eq(t, "TN Oct", ComputePT(PTInput{State: "TN", Period: d(2026, 10, 1), MonthlyGross: r(6000)}), 0)
	eq(t, "DL none", ComputePT(PTInput{State: "DL", Period: d(2026, 10, 1), MonthlyGross: r(90000)}), 0)
}

func TestAnnualTaxNewRegime(t *testing.T) {
	eq(t, "12L nil (rebate)", AnnualTax(r(1200000), NewRegime), 0)
	eq(t, "13L", AnnualTax(r(1300000), NewRegime), r(78000))
	eq(t, "12.1L marginal relief", AnnualTax(r(1210000), NewRegime), r(10400))
	// 20L: 20k+40k+60k+80k = 2,00,000 + 4% = 2,08,000
	eq(t, "20L", AnnualTax(r(2000000), NewRegime), r(208000))
}

func TestMonthlyTDS(t *testing.T) {
	// ₹1.25L/month all year, April: annual 15L, taxable 14.25L.
	// slab: 20k+40k+33,750 = 93,750 ; cess 3,750 -> 97,500 ; /12 = 8,125
	res := ComputeTDS(TDSInput{Period: d(2026, 4, 1), Regime: "new", GrossThisMonth: r(125000), ProjectedMonthly: r(125000)})
	eq(t, "annual", res.AnnualTax, r(97500))
	eq(t, "april tds", res.ThisMonth, r(8125))

	low := ComputeTDS(TDSInput{Period: d(2026, 4, 1), Regime: "new", GrossThisMonth: r(30000), ProjectedMonthly: r(30000)})
	eq(t, "restaurant staff nil", low.ThisMonth, 0)
}
