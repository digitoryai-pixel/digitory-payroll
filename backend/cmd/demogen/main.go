// Command demogen produces the demo dataset the web UI uses when no API is
// configured. Every number is computed by the real engines, so the demo is a
// faithful preview: go run ./cmd/demogen > ../web/lib/demo-data.json
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"time"

	"github.com/digitoryai-pixel/digitory-payroll/backend/internal/api"
	"github.com/digitoryai-pixel/digitory-payroll/backend/internal/attendance"
	"github.com/digitoryai-pixel/digitory-payroll/backend/internal/compliance"
	"github.com/digitoryai-pixel/digitory-payroll/backend/internal/exports"
	"github.com/digitoryai-pixel/digitory-payroll/backend/internal/payroll"
	"github.com/digitoryai-pixel/digitory-payroll/backend/internal/servicecharge"
)

type outlet struct {
	ID, Name, City, State string
}

type emp struct {
	ID, Code, Name, Gender, Designation, Department, Grade, OutletID, UAN, ESIIP, Bank, IFSC, DOJ string
	Gross                                                                                         int64
	Shift                                                                                         string
}

var rs = compliance.Rupees

var outlets = []outlet{
	{"o1", "Indiranagar", "Bengaluru", "KA"},
	{"o2", "Whitefield", "Bengaluru", "KA"},
	{"o3", "Lower Parel", "Mumbai", "MH"},
}

var emps = []emp{
	{"e01", "DG001", "Ravi Kumar", "M", "Captain", "Service", "captain", "o1", "100200300401", "5100200301", "50100234567801", "HDFC0001234", "2023-04-10", rs(24000), "split"},
	{"e02", "DG002", "Meena S", "F", "Steward", "Service", "steward", "o1", "100200300402", "5100200302", "50100234567802", "HDFC0001234", "2024-06-01", rs(18000), "split"},
	{"e03", "DG003", "Arjun Rao", "M", "Bartender", "Bar", "bartender", "o1", "100200300403", "5100200303", "50100234567803", "ICIC0004321", "2022-11-15", rs(22000), "night"},
	{"e04", "DG004", "Lakshmi N", "F", "Commis Chef", "Kitchen", "kitchen", "o1", "100200300404", "5100200304", "50100234567804", "SBIN0007788", "2025-01-20", rs(17000), "split"},
	{"e05", "DG005", "Imran Khan", "M", "Sous Chef", "Kitchen", "kitchen_lead", "o1", "100200300405", "", "50100234567805", "HDFC0001234", "2021-08-01", rs(42000), "split"},
	{"e06", "DG006", "Priya Menon", "F", "Outlet Manager", "Management", "manager", "o1", "100200300406", "", "50100234567806", "KKBK0000123", "2020-02-17", rs(125000), "split"},
	{"e07", "DG007", "Suresh B", "M", "Steward", "Service", "steward", "o2", "100200300407", "5100200307", "50100234567807", "HDFC0001234", "2025-09-08", rs(17500), "split"},
	{"e08", "DG008", "Kavya R", "F", "Hostess", "Service", "steward", "o2", "100200300408", "5100200308", "50100234567808", "UTIB0000456", "2024-12-02", rs(19000), "split"},
	{"e09", "DG009", "Manoj T", "M", "Line Cook", "Kitchen", "kitchen", "o2", "100200300409", "5100200309", "50100234567809", "SBIN0007788", "2023-07-19", rs(20000), "split"},
	{"e10", "DG010", "Rahul Patil", "M", "Captain", "Service", "captain", "o3", "100200300410", "5100200310", "50100234567810", "HDFC0005678", "2022-03-03", rs(26000), "split"},
	{"e11", "DG011", "Sneha Joshi", "F", "Steward", "Service", "steward", "o3", "100200300411", "5100200311", "50100234567811", "HDFC0005678", "2025-05-12", rs(21000), "split"},
	{"e12", "DG012", "Vikram Shetty", "M", "Bar Manager", "Bar", "manager", "o3", "100200300412", "", "50100234567812", "ICIC0004321", "2019-10-21", rs(68000), "night"},
}

var shifts = map[string]attendance.Shift{
	"split": {Segments: []attendance.Segment{{Start: "11:00", End: "15:00"}, {Start: "18:30", End: "23:30"}}, GraceMinutes: 10, HalfDayMinutes: 240, FullDayMinutes: 480, OTThresholdMinutes: 30},
	"night": {Segments: []attendance.Segment{{Start: "17:00", End: "01:30"}}, GraceMinutes: 10, HalfDayMinutes: 240, FullDayMinutes: 480, OTThresholdMinutes: 30},
}

func main() {
	ist, _ := time.LoadLocation("Asia/Kolkata")
	period := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	days := payroll.DaysIn(period)

	type attRow struct {
		EmployeeID    string   `json:"employee_id"`
		Code          string   `json:"code"`
		Name          string   `json:"name"`
		Outlet        string   `json:"outlet"`
		WorkDate      string   `json:"work_date"`
		Status        string   `json:"status"`
		WorkedMinutes int      `json:"worked_minutes"`
		LateMinutes   int      `json:"late_minutes"`
		OTMinutes     int      `json:"ot_minutes"`
		Flags         []string `json:"flags"`
	}
	var att []attRow
	present := map[string]float64{}
	absent := map[string]float64{}
	ot := map[string]int{}
	flagged := 0

	outletName := map[string]string{}
	for _, o := range outlets {
		outletName[o.ID] = o.Name
	}

	for ei, e := range emps {
		sh := shifts[e.Shift]
		for d := 1; d <= days; d++ {
			wd := time.Date(2026, 11, d, 0, 0, 0, 0, ist)
			weekOff := (d+ei)%7 == 0 // staggered weekly offs, as restaurants roster them
			seed := (d*7 + ei*13) % 29
			var punches []attendance.Punch
			ws, _ := sh.Windows(wd, ist)
			first, last := ws[0].Start, ws[len(ws)-1].End
			switch {
			case weekOff:
			case seed == 3 && ei%3 == 0: // absent
			case seed == 5: // half day: only lunch segment
				punches = []attendance.Punch{{At: first.Add(-5 * time.Minute)}, {At: first.Add(5*time.Hour + 30*time.Minute)}}
			default:
				in := first.Add(time.Duration(seed%5-3) * 4 * time.Minute)
				out := last.Add(time.Duration(seed%3) * 8 * time.Minute)
				if seed == 11 { // late
					in = first.Add(38 * time.Minute)
				}
				if seed == 17 { // weekend rush: stays back
					out = last.Add(95 * time.Minute)
				}
				var fl []string
				if seed == 19 && ei%2 == 1 {
					fl = []string{"outside_geofence"}
					flagged++
				}
				if len(ws) == 2 {
					punches = []attendance.Punch{{At: in, Flags: fl}, {At: ws[0].End.Add(4 * time.Minute)}, {At: ws[1].Start.Add(-6 * time.Minute)}, {At: out}}
				} else {
					punches = []attendance.Punch{{At: in, Flags: fl}, {At: out}}
				}
			}
			day := attendance.Compute(sh, wd, ist, punches, weekOff, false)
			att = append(att, attRow{e.ID, e.Code, e.Name, outletName[e.OutletID], wd.Format("2006-01-02"), day.Status, day.WorkedMinutes, day.LateMinutes, day.OTMinutes, day.Flags})
			switch day.Status {
			case "P", "WO", "H":
				if day.Status == "P" {
					present[e.ID]++
				}
			case "HD":
				present[e.ID] += 0.5
				absent[e.ID] += 0.5
			case "A":
				absent[e.ID]++
			}
			ot[e.ID] += day.OTMinutes
		}
	}

	// Service charge pools (₹ collected at the Digitory POS)
	gp := map[string]float64{"manager": 0, "captain": 1.5, "bartender": 1.25, "steward": 1, "kitchen_lead": 1.25, "kitchen": 1}
	poolGross := map[string]int64{"o1": rs(61850), "o2": rs(27400), "o3": rs(38650)}
	svc := map[string]int64{}
	type poolOut struct {
		ID            string           `json:"id"`
		OutletID      string           `json:"outlet_id"`
		Outlet        string           `json:"outlet"`
		Period        string           `json:"period"`
		GrossAmount   int64            `json:"gross_amount"`
		PosCollected  int64            `json:"pos_collected"`
		RetentionBps  int64            `json:"retention_bps"`
		Method        string           `json:"method"`
		Status        string           `json:"status"`
		Distributable int64            `json:"distributable"`
		Staff         int              `json:"staff"`
		Allocations   []map[string]any `json:"allocations"`
	}
	var pools []poolOut
	for _, o := range outlets {
		var members []servicecharge.Member
		for _, e := range emps {
			if e.OutletID == o.ID && gp[e.Grade] > 0 {
				members = append(members, servicecharge.Member{EmployeeID: e.ID, Grade: e.Grade, DaysPresent: present[e.ID]})
			}
		}
		p := servicecharge.Pool{Gross: poolGross[o.ID], RetentionBps: 1000, Method: "points", GradePoints: gp, DefaultPoint: 1}
		allocs := servicecharge.Distribute(p, members)
		var al []map[string]any
		for _, a := range allocs {
			svc[a.EmployeeID] = a.Amount
			for _, e := range emps {
				if e.ID == a.EmployeeID {
					al = append(al, map[string]any{"employee_id": e.ID, "code": e.Code, "name": e.Name, "grade": e.Grade, "days_present": a.DaysPresent, "points": a.Points, "amount": a.Amount})
				}
			}
		}
		pools = append(pools, poolOut{"pool-" + o.ID, o.ID, o.Name, "2026-11-01", p.Gross, p.Gross, 1000, "points", "distributed", p.Distributable(), len(al), al})
	}

	// Payroll
	type slip struct {
		ID              string         `json:"id"`
		EmployeeID      string         `json:"employee_id"`
		Code            string         `json:"code"`
		Name            string         `json:"name"`
		Outlet          string         `json:"outlet"`
		Designation     string         `json:"designation"`
		PayableDays     float64        `json:"payable_days"`
		LOPDays         float64        `json:"lop_days"`
		OTMinutes       int            `json:"ot_minutes"`
		Gross           int64          `json:"gross"`
		TotalDeductions int64          `json:"total_deductions"`
		Net             int64          `json:"net"`
		Earnings        []payroll.Line `json:"earnings"`
		Deductions      []payroll.Line `json:"deductions"`
		Employer        []payroll.Line `json:"employer"`
		HTML            string         `json:"-"`
	}
	var slips []slip
	var rows []exports.Row
	var totG, totN, totD, totER int64
	htmls := map[string]string{}
	for _, e := range emps {
		state := ""
		for _, o := range outlets {
			if o.ID == e.OutletID {
				state = o.State
			}
		}
		// YTD: assume same gross Apr–Oct (7 months) with the engine's own TDS each month.
		in := payroll.Input{PeriodStart: period, Settings: payroll.DefaultSettings(), Gender: e.Gender, WorkState: state,
			PFApplicable: true, EPSEligible: true, ESIApplicable: true, TaxRegime: "new", OTEligible: e.Grade != "manager",
			Components: api.DefaultStructure(e.Gross), PayableDays: float64(days) - absent[e.ID], OTMinutes: ot[e.ID],
			ServiceCharge: svc[e.ID]}
		var ytdG, ytdT, ytdPT int64
		for m := time.April; m < time.November; m++ {
			prev := in
			prev.PeriodStart = time.Date(2026, m, 1, 0, 0, 0, 0, time.UTC)
			prev.PayableDays, prev.OTMinutes, prev.ServiceCharge = float64(payroll.DaysIn(prev.PeriodStart)), 0, svc[e.ID]
			prev.TaxableGrossYTD, prev.TDSYTD, prev.PTYTD = ytdG, ytdT, ytdPT
			p := payroll.Compute(prev)
			ytdG += p.Statutory.TaxableGross
			ytdT += p.Statutory.TDS.ThisMonth
			ytdPT += p.Statutory.PT
		}
		in.TaxableGrossYTD, in.TDSYTD, in.PTYTD = ytdG, ytdT, ytdPT
		p := payroll.Compute(in)
		id := "ps-" + e.ID
		slips = append(slips, slip{id, e.ID, e.Code, e.Name, outletName[e.OutletID], e.Designation, p.PayableDays, p.LOPDays, p.OTMinutes,
			p.Gross, p.TotalDeductions, p.Net, p.Earnings, nn(p.Deductions), nn(p.Employer), ""})
		htmls[id] = dataURI.ReplaceAllString(api.RenderPayslipHTML(api.PayslipView{
			Tenant: "Toit Hospitality", LegalEntity: "Toit Hospitality Pvt. Ltd.", PFCode: "KNBNG0012345000",
			Code: e.Code, Name: e.Name, Designation: e.Designation, Department: e.Department, Outlet: outletName[e.OutletID],
			UAN: e.UAN, PAN: "ABCPK" + e.Code[2:] + "K", ESI: e.ESIIP, Bank: e.Bank, IFSC: e.IFSC, Regime: "new",
			DOJ: mustDate(e.DOJ), Period: period, DaysInMonth: p.DaysInMonth, PayableDays: p.PayableDays, LOPDays: p.LOPDays,
			OTMinutes: p.OTMinutes, Earnings: p.Earnings, Deductions: p.Deductions, Employer: p.Employer,
			Gross: p.Gross, TotalDeductions: p.TotalDeductions, Net: p.Net, RunStatus: "computed",
		}), "/lockup_navy_text.png")
		st := p.Statutory
		rows = append(rows, exports.Row{EmployeeCode: e.Code, Name: e.Name, UAN: e.UAN, ESIIP: e.ESIIP, BankAccount: e.Bank, IFSC: e.IFSC,
			Gross: p.Gross, Net: p.Net, PFWages: st.PF.PFWages, EPSWages: st.PF.EPSWages, EDLIWages: st.PF.EDLIWages,
			PFEmployee: st.PF.Employee, EPSEmployer: st.PF.EmployerEPS, EPFEmployer: st.PF.EmployerEPF, EDLIEmployer: st.PF.EmployerEDLI,
			PFAdmin: st.PF.AdminCharges, ESIWages: st.ESI.Wages, ESIEmployee: st.ESI.Employee, ESIEmployer: st.ESI.Employer,
			PT: st.PT, TDS: st.TDS.ThisMonth, LWFEmployee: st.LWFEmployee, LWFEmployer: st.LWFEmployer, NCPDays: p.LOPDays, PayableDays: p.PayableDays})
		totG += p.Gross
		totN += p.Net
		totD += p.TotalDeductions
		for _, l := range p.Employer {
			totER += l.Amount
		}
	}

	var empOut []map[string]any
	for _, e := range emps {
		empOut = append(empOut, map[string]any{"id": e.ID, "code": e.Code, "name": e.Name, "designation": e.Designation, "department": e.Department,
			"grade": e.Grade, "status": "active", "doj": e.DOJ, "gender": e.Gender, "outlet_id": e.OutletID, "outlet": outletName[e.OutletID],
			"uan": e.UAN, "digitory_staff_id": "st-" + e.Code, "monthly_gross": e.Gross, "esi_ip_number": e.ESIIP,
			"bank_account": e.Bank, "bank_ifsc": e.IFSC, "tax_regime": "new", "pf_applicable": true, "esi_applicable": true,
			"components": api.DefaultStructure(e.Gross)})
	}
	var outOut []map[string]any
	for _, o := range outlets {
		n := 0
		for _, e := range emps {
			if e.OutletID == o.ID {
				n++
			}
		}
		outOut = append(outOut, map[string]any{"id": o.ID, "name": o.Name, "city": o.City, "state_code": o.State, "headcount": n, "digitory_outlet_id": "dg-" + o.ID})
	}
	run := map[string]any{"id": "run-2026-11", "period": "2026-11-01", "status": "computed", "legal_entity": "Toit Hospitality Pvt. Ltd.",
		"legal_entity_id": "le1", "computed_at": "2026-12-01T10:12:00+05:30",
		"totals":   map[string]any{"employees": len(slips), "gross": totG, "deductions": totD, "net": totN, "employer_cost": totG + totER, "skipped": []string{}},
		"payslips": slips}
	prev := map[string]any{"id": "run-2026-10", "period": "2026-10-01", "status": "locked", "legal_entity": "Toit Hospitality Pvt. Ltd.", "legal_entity_id": "le1",
		"locked_at": "2026-11-01T18:40:00+05:30", "totals": map[string]any{"employees": len(slips), "gross": totG * 97 / 100, "net": totN * 97 / 100, "employer_cost": (totG + totER) * 97 / 100}}

	out := map[string]any{
		"tenant":         map[string]any{"name": "Toit Hospitality", "digitory_account_id": "acc_toit"},
		"legal_entities": []map[string]any{{"id": "le1", "name": "Toit Hospitality Pvt. Ltd.", "state_code": "KA"}},
		"outlets":        outOut,
		"employees":      empOut,
		"attendance":     att,
		"pools":          pools,
		"runs":           []any{run, prev},
		"payslip_html":   htmls,
		"exports": map[string]any{
			"ecr": string(exports.ECR(rows)), "esic": string(exports.ESIC(rows)), "bank": string(exports.BankCSV(rows, "Salary Nov 2026")),
			"journal": exports.Journal(rows),
		},
		"flagged_punches_7d": flagged,
		"grade_points":       gp,
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", " ")
	if err := enc.Encode(out); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// The web app serves the logo itself; keep the demo JSON small.
var dataURI = regexp.MustCompile(`data:image/png;base64,[A-Za-z0-9+/=]+`)

func nn(l []payroll.Line) []payroll.Line {
	if l == nil {
		return []payroll.Line{}
	}
	return l
}

func mustDate(s string) time.Time {
	t, _ := time.Parse("2006-01-02", s)
	return t
}
