// Package payroll computes a monthly payslip from salary structure,
// attendance, service-charge share and one-off adjustments. Pure functions —
// persistence lives in the store package.
package payroll

import (
	"time"

	"github.com/digitoryai-pixel/digitory-payroll/backend/internal/compliance"
)

type Component struct {
	Code    string `json:"code"`
	Name    string `json:"name"`
	Monthly int64  `json:"monthly"` // paise
	IsWage  bool   `json:"is_wage"` // Basic / DA / retaining allowance
}

type Adjustment struct {
	Kind    string `json:"kind"` // earning | deduction
	Code    string `json:"code"`
	Name    string `json:"name"`
	Amount  int64  `json:"amount"`
	Taxable bool   `json:"taxable"`
}

type Settings struct {
	OTDivisorDays         int     // days used to derive the hourly rate (default 26)
	OTHoursPerDay         int     // default 8
	OTMultiplier          float64 // Code on Wages: twice the ordinary rate
	ServiceChargeInESI    bool
	PFCovered, ESICovered bool // establishment level
}

func DefaultSettings() Settings {
	return Settings{OTDivisorDays: 26, OTHoursPerDay: 8, OTMultiplier: 2, ServiceChargeInESI: true, PFCovered: true, ESICovered: true}
}

type Input struct {
	PeriodStart time.Time // first day of month (UTC date)
	Settings    Settings

	// Employee
	Gender        string
	DOB           time.Time
	WorkState     string
	PFApplicable  bool
	PFOnActual    bool
	EPSEligible   bool
	ESIApplicable bool
	ESIContinuing bool
	IsPwD         bool
	OTEligible    bool
	TaxRegime     string
	OldRegimeDeds int64

	Components    []Component
	PayableDays   float64
	OTMinutes     int
	ServiceCharge int64
	Adjustments   []Adjustment

	// Year to date (this tax year, before this month)
	TaxableGrossYTD int64
	TDSYTD          int64
	PTYTD           int64
}

type Line struct {
	Code   string `json:"code"`
	Name   string `json:"name"`
	Amount int64  `json:"amount"`
}

type Payslip struct {
	DaysInMonth     int       `json:"days_in_month"`
	PayableDays     float64   `json:"payable_days"`
	LOPDays         float64   `json:"lop_days"`
	OTMinutes       int       `json:"ot_minutes"`
	Earnings        []Line    `json:"earnings"`
	Deductions      []Line    `json:"deductions"`
	Employer        []Line    `json:"employer"`
	Gross           int64     `json:"gross"`
	TotalDeductions int64     `json:"total_deductions"`
	Net             int64     `json:"net"`
	Statutory       Statutory `json:"statutory"`
}

type Statutory struct {
	Remuneration   int64                `json:"remuneration"`
	WageComponents int64                `json:"wage_components"`
	StatutoryWages int64                `json:"statutory_wages"`
	PF             compliance.PFResult  `json:"pf"`
	ESI            compliance.ESIResult `json:"esi"`
	TDS            compliance.TDSResult `json:"tds"`
	PT             int64                `json:"pt"`
	LWFEmployee    int64                `json:"lwf_employee"`
	LWFEmployer    int64                `json:"lwf_employer"`
	TaxableGross   int64                `json:"taxable_gross"`
}

func DaysIn(period time.Time) int {
	return time.Date(period.Year(), period.Month()+1, 0, 0, 0, 0, 0, time.UTC).Day()
}

func prorate(amount int64, payable float64, days int) int64 {
	// Prorate for loss of pay and round to the nearest rupee.
	v := float64(amount) * payable / float64(days) / 100
	return int64(v+0.5) * 100
}

func Compute(in Input) Payslip {
	s := in.Settings
	start := time.Date(in.PeriodStart.Year(), in.PeriodStart.Month(), 1, 0, 0, 0, 0, time.UTC)
	days := DaysIn(start)
	end := start.AddDate(0, 0, days-1)
	payable := in.PayableDays
	if payable > float64(days) {
		payable = float64(days)
	}
	ps := Payslip{DaysInMonth: days, PayableDays: payable, LOPDays: float64(days) - payable, OTMinutes: in.OTMinutes}

	// Fixed earnings, prorated for loss of pay.
	var remuneration, wageComps, fullMonthWages, fixedGrossFull int64
	for _, c := range in.Components {
		amt := prorate(c.Monthly, payable, days)
		ps.Earnings = append(ps.Earnings, Line{c.Code, c.Name, amt})
		remuneration += amt
		fixedGrossFull += c.Monthly
		if c.IsWage {
			wageComps += amt
			fullMonthWages += c.Monthly
		}
	}
	statWages := compliance.StatutoryWages(wageComps, remuneration)
	fullStatWages := compliance.StatutoryWages(fullMonthWages, fixedGrossFull)

	// Overtime at twice the ordinary hourly rate of wages.
	var ot int64
	if in.OTEligible && in.OTMinutes > 0 && s.OTDivisorDays > 0 && s.OTHoursPerDay > 0 {
		hourly := float64(fullStatWages) / float64(s.OTDivisorDays*s.OTHoursPerDay)
		ot = int64(hourly*float64(in.OTMinutes)/60*s.OTMultiplier + 0.5)
		ot = ((ot + 50) / 100) * 100
		ps.Earnings = append(ps.Earnings, Line{"OT", "Overtime", ot})
	}
	if in.ServiceCharge > 0 {
		ps.Earnings = append(ps.Earnings, Line{"SVC", "Service charge share", in.ServiceCharge})
	}
	var adjEarn, adjEarnTaxable int64
	for _, a := range in.Adjustments {
		if a.Kind == "earning" {
			ps.Earnings = append(ps.Earnings, Line{a.Code, a.Name, a.Amount})
			adjEarn += a.Amount
			if a.Taxable {
				adjEarnTaxable += a.Amount
			}
		}
	}
	for _, l := range ps.Earnings {
		ps.Gross += l.Amount
	}

	st := Statutory{Remuneration: remuneration, WageComponents: wageComps, StatutoryWages: statWages}

	// EPF
	if s.PFCovered && in.PFApplicable {
		st.PF = compliance.ComputePF(compliance.PFInput{
			PeriodStart: start, PeriodEnd: end, Wages: statWages,
			OnActualWages: in.PFOnActual, EPSEligible: in.EPSEligible, DOB: in.DOB,
		})
		ps.Deductions = append(ps.Deductions, Line{"PF", "Provident Fund", st.PF.Employee})
		ps.Employer = append(ps.Employer,
			Line{"EPF_ER", "Employer EPF", st.PF.EmployerEPF},
			Line{"EPS_ER", "Employer EPS", st.PF.EmployerEPS},
			Line{"EDLI_ER", "EDLI", st.PF.EmployerEDLI},
			Line{"PF_ADMIN", "PF admin charges", st.PF.AdminCharges})
	}

	// ESI
	if s.ESICovered && in.ESIApplicable {
		base := remuneration + ot + adjEarn
		if s.ServiceChargeInESI {
			base += in.ServiceCharge
		}
		st.ESI = compliance.ComputeESI(compliance.ESIInput{
			PeriodStart: start, FixedGross: fixedGrossFull, ContributionBase: base,
			PayableDays: payable, IsPwD: in.IsPwD, ContinuingPeriod: in.ESIContinuing,
		})
		if st.ESI.Covered {
			ps.Deductions = append(ps.Deductions, Line{"ESI", "Employee State Insurance", st.ESI.Employee})
			ps.Employer = append(ps.Employer, Line{"ESI_ER", "Employer ESI", st.ESI.Employer})
		}
	}

	// Professional tax
	st.PT = compliance.ComputePT(compliance.PTInput{State: in.WorkState, Period: start, Gender: in.Gender, MonthlyGross: ps.Gross})
	if st.PT > 0 {
		ps.Deductions = append(ps.Deductions, Line{"PT", "Professional Tax", st.PT})
	}

	// Labour welfare fund
	st.LWFEmployee, st.LWFEmployer = compliance.ComputeLWF(in.WorkState, start)
	if st.LWFEmployee > 0 {
		ps.Deductions = append(ps.Deductions, Line{"LWF", "Labour Welfare Fund", st.LWFEmployee})
		ps.Employer = append(ps.Employer, Line{"LWF_ER", "Employer LWF", st.LWFEmployer})
	}

	// TDS
	st.TaxableGross = ps.Gross - (adjEarn - adjEarnTaxable)
	monthIdx := int(start.Month()+12-time.April) % 12
	remaining := int64(11 - monthIdx)
	projectedMonthlyPT := compliance.ComputePT(compliance.PTInput{State: in.WorkState, Period: start, Gender: in.Gender, MonthlyGross: fixedGrossFull})
	st.TDS = compliance.ComputeTDS(compliance.TDSInput{
		Period: start, Regime: in.TaxRegime,
		GrossYTD: in.TaxableGrossYTD, GrossThisMonth: st.TaxableGross, ProjectedMonthly: fixedGrossFull,
		PTYTDAndThisMonth: in.PTYTD + st.PT, ProjectedPT: projectedMonthlyPT * remaining,
		EmployeePFAnnual: st.PF.Employee * 12, OtherDeductions: in.OldRegimeDeds,
		TDSDeductedYTD: in.TDSYTD,
	})
	if st.TDS.ThisMonth > 0 {
		ps.Deductions = append(ps.Deductions, Line{"TDS", "Income tax (TDS)", st.TDS.ThisMonth})
	}

	for _, a := range in.Adjustments {
		if a.Kind == "deduction" {
			ps.Deductions = append(ps.Deductions, Line{a.Code, a.Name, a.Amount})
		}
	}
	for _, l := range ps.Deductions {
		ps.TotalDeductions += l.Amount
	}
	ps.Net = ps.Gross - ps.TotalDeductions
	ps.Statutory = st
	return ps
}
