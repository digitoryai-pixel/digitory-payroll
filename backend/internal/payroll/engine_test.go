package payroll

import (
	"testing"
	"time"

	"github.com/digitoryai-pixel/digitory-payroll/backend/internal/compliance"
)

var rs = compliance.Rupees

func steward() Input {
	return Input{
		PeriodStart: time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC),
		Settings:    DefaultSettings(),
		Gender:      "M", WorkState: "KA", PFApplicable: true, EPSEligible: true, ESIApplicable: true, TaxRegime: "new", OTEligible: true,
		Components: []Component{
			{"BASIC", "Basic", rs(8000), true},
			{"HRA", "HRA", rs(4000), false},
			{"SPL", "Special allowance", rs(6000), false},
		},
		PayableDays: 30,
	}
}

func line(ls []Line, code string) int64 {
	for _, l := range ls {
		if l.Code == code {
			return l.Amount
		}
	}
	return -1
}

func TestStewardFullMonth(t *testing.T) {
	p := Compute(steward())
	// 50% rule: basic 8k < half of 18k -> statutory wages 9k
	if p.Statutory.StatutoryWages != rs(9000) {
		t.Fatalf("stat wages %d", p.Statutory.StatutoryWages)
	}
	if got := line(p.Deductions, "PF"); got != rs(1080) {
		t.Errorf("pf %d", got)
	}
	if got := line(p.Deductions, "ESI"); got != rs(135) {
		t.Errorf("esi %d", got)
	}
	if got := line(p.Deductions, "PT"); got != -1 {
		t.Errorf("pt should be nil under 25k in KA: %d", got)
	}
	if p.Gross != rs(18000) || p.Net != rs(18000-1080-135) {
		t.Errorf("gross %d net %d", p.Gross, p.Net)
	}
}

func TestLOPOvertimeAndServiceCharge(t *testing.T) {
	in := steward()
	in.PayableDays = 27 // 3 days LOP
	in.OTMinutes = 600  // 10 hours
	in.ServiceCharge = rs(4500)
	p := Compute(in)
	if got := line(p.Earnings, "BASIC"); got != rs(7200) {
		t.Errorf("prorated basic %d", got)
	}
	// hourly = 9000/(26*8)=43.27 ; 10h x 2 = 865.38 -> ₹865
	if got := line(p.Earnings, "OT"); got != rs(865) {
		t.Errorf("ot %d", got)
	}
	if got := line(p.Earnings, "SVC"); got != rs(4500) {
		t.Errorf("svc %d", got)
	}
	// gross = 16200 + 865 + 4500 = 21565 ; ESI fixed gross 18k -> covered, base incl OT + svc
	if p.Gross != rs(21565) {
		t.Errorf("gross %d", p.Gross)
	}
	if got := line(p.Deductions, "ESI"); got != rs(162) { // 0.75% of 21565 = 161.74 -> 162
		t.Errorf("esi %d", got)
	}
}

func TestManagerTDSAndPT(t *testing.T) {
	in := steward()
	in.Components = []Component{
		{"BASIC", "Basic", rs(60000), true},
		{"HRA", "HRA", rs(30000), false},
		{"SPL", "Special allowance", rs(35000), false},
	}
	in.PeriodStart = time.Date(2026, 4, 1, 0, 0, 0, 0, time.UTC)
	p := Compute(in)
	if got := line(p.Deductions, "TDS"); got != rs(8125) {
		t.Errorf("tds %d", got)
	}
	if got := line(p.Deductions, "PT"); got != rs(200) {
		t.Errorf("pt %d", got)
	}
	if got := line(p.Deductions, "ESI"); got != -1 {
		t.Errorf("esi should not apply: %d", got)
	}
	if got := line(p.Deductions, "PF"); got != rs(1800) { // April 2026: ₹15k ceiling
		t.Errorf("pf %d", got)
	}
}
