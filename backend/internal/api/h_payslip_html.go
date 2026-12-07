package api

import (
	"database/sql"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"html/template"
	"net/http"
	"strings"
	"time"

	"github.com/digitoryai-pixel/digitory-payroll/backend/internal/payroll"
)

//go:embed assets/lockup_navy_text.png
var lockupPNG []byte

var lockupDataURI = template.URL("data:image/png;base64," + base64.StdEncoding.EncodeToString(lockupPNG))

type PayslipView struct {
	Tenant, LegalEntity, PFCode         string
	Code, Name, Designation, Department string
	Outlet, UAN, PAN, ESI, Bank, IFSC   string
	Regime                              string
	DOJ, Period                         time.Time
	DaysInMonth                         int
	PayableDays, LOPDays                float64
	OTMinutes                           int
	Earnings, Deductions, Employer      []payroll.Line
	Gross, TotalDeductions, Net         int64
	RunStatus                           string
}

func inr(p int64) string {
	neg := p < 0
	if neg {
		p = -p
	}
	rup, paise := p/100, p%100
	s := []byte{}
	str := itoa(rup)
	// Indian grouping: last 3, then 2s
	n := len(str)
	for i, c := range str {
		pos := n - i
		s = append(s, byte(c))
		if pos > 1 && (pos == 4 || (pos > 4 && (pos-4)%2 == 0)) {
			s = append(s, ',')
		}
	}
	out := "₹" + string(s) + "." + pad2(paise)
	if neg {
		return "-" + out
	}
	return out
}

func itoa(n int64) string {
	if n == 0 {
		return "0"
	}
	var b []byte
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	return string(b)
}

func pad2(n int64) string {
	if n < 10 {
		return "0" + itoa(n)
	}
	return itoa(n)
}

func mask(acct string) string {
	if len(acct) <= 4 {
		return acct
	}
	return strings.Repeat("•", len(acct)-4) + acct[len(acct)-4:]
}

var payslipTmpl = template.Must(template.New("p").Funcs(template.FuncMap{"inr": inr, "mask": mask}).Parse(`<!DOCTYPE html>
<html lang="en"><head><meta charset="utf-8"><title>Payslip {{.Code}} {{.Period.Format "Jan 2006"}}</title>
<link href="https://fonts.googleapis.com/css2?family=Poppins:wght@400;600&display=swap" rel="stylesheet">
<style>
 :root{--orange:#FF5A10;--navy:#223345;--bg:#F5F7FA;--gray:#556677;--key:#EEF4FA;--ol:#FFF1EA}
 *{box-sizing:border-box} body{font-family:Poppins,Helvetica,Arial,sans-serif;color:var(--navy);margin:0;background:#e9edf2}
 .page{max-width:820px;margin:24px auto;background:#fff;box-shadow:0 2px 12px rgba(0,0,0,.08)}
 header{display:flex;justify-content:space-between;align-items:center;padding:18px 26px;border-bottom:4px solid var(--orange)}
 header img{height:34px} header .lbl{text-align:right} header .lbl b{color:var(--orange);font-size:13px;display:block}
 header .lbl span{color:var(--gray);font-size:11px}
 .co{padding:14px 26px 4px;font-size:12px;color:var(--gray)} .co b{color:var(--navy);font-size:15px;display:block}
 .meta{display:grid;grid-template-columns:repeat(4,1fr);gap:0;margin:12px 26px;border:1px solid #DDE3EA}
 .meta div{padding:8px 10px;font-size:11px;border-bottom:1px solid #DDE3EA} .meta div:nth-child(odd){background:var(--key);font-weight:600}
 .kpi{display:flex;margin:14px 26px;background:var(--ol);border-top:1.5px solid var(--orange)}
 .kpi div{flex:1;text-align:center;padding:10px} .kpi b{display:block;color:var(--orange);font-size:18px} .kpi span{font-size:11px}
 .cols{display:grid;grid-template-columns:1fr 1fr;gap:16px;margin:0 26px;align-items:start}
 table{width:100%;border-collapse:collapse;font-size:12px} th{background:var(--navy);color:#fff;text-align:left;padding:7px 9px;border-top:1.5px solid var(--orange)}
 td{padding:6px 9px;border-bottom:1px solid #DDE3EA} tr:nth-child(even) td{background:var(--bg)} td.r,th.r{text-align:right}
 tfoot td{font-weight:600;background:var(--key)!important}
 .er{margin:16px 26px} .net{margin:16px 26px;padding:14px 16px;background:var(--navy);color:#fff;display:flex;justify-content:space-between;font-size:15px}
 .net b{color:var(--orange);font-size:20px}
 footer{background:var(--navy);border-top:2px solid var(--orange);color:#AABCCC;font-size:10px;padding:10px 26px;display:flex;justify-content:space-between;margin-top:20px}
 footer b{color:#fff}
 .draft{color:#c0392b;font-weight:600}
 @media print{body{background:#fff}.page{box-shadow:none;margin:0}}
</style></head><body><div class="page">
<header><img src="` + string(lockupDataURI) + `" alt="Digitory"><div class="lbl"><b>PAYSLIP</b><span>{{.Period.Format "January 2006"}}{{if ne .RunStatus "locked"}} · <span class="draft">DRAFT</span>{{end}}</span></div></header>
<div class="co"><b>{{.LegalEntity}}</b>{{.Tenant}}{{if .PFCode}} · PF Code {{.PFCode}}{{end}}</div>
<div class="meta">
 <div>Employee</div><div>{{.Name}} ({{.Code}})</div><div>Designation</div><div>{{.Designation}}</div>
 <div>Outlet</div><div>{{.Outlet}}</div><div>Date of joining</div><div>{{.DOJ.Format "02 Jan 2006"}}</div>
 <div>UAN</div><div>{{.UAN}}</div><div>ESI IP no.</div><div>{{.ESI}}</div>
 <div>PAN</div><div>{{.PAN}}</div><div>Bank A/c</div><div>{{mask .Bank}} {{.IFSC}}</div>
 <div>Days in month</div><div>{{.DaysInMonth}}</div><div>Paid days / LOP</div><div>{{.PayableDays}} / {{.LOPDays}}</div>
 <div>Overtime</div><div>{{.OTMinutes}} min</div><div>Tax regime</div><div>{{.Regime}}</div>
</div>
<div class="kpi"><div><b>{{inr .Gross}}</b><span>Gross earnings</span></div><div><b>{{inr .TotalDeductions}}</b><span>Deductions</span></div><div><b>{{inr .Net}}</b><span>Net pay</span></div></div>
<div class="cols">
 <table><thead><tr><th>Earnings</th><th class="r">Amount</th></tr></thead><tbody>
 {{range .Earnings}}<tr><td>{{.Name}}</td><td class="r">{{inr .Amount}}</td></tr>{{end}}</tbody>
 <tfoot><tr><td>Total</td><td class="r">{{inr .Gross}}</td></tr></tfoot></table>
 <table><thead><tr><th>Deductions</th><th class="r">Amount</th></tr></thead><tbody>
 {{range .Deductions}}<tr><td>{{.Name}}</td><td class="r">{{inr .Amount}}</td></tr>{{end}}</tbody>
 <tfoot><tr><td>Total</td><td class="r">{{inr .TotalDeductions}}</td></tr></tfoot></table>
</div>
{{if .Employer}}<div class="er"><table><thead><tr><th>Employer contributions (not deducted from pay)</th><th class="r">Amount</th></tr></thead><tbody>
{{range .Employer}}<tr><td>{{.Name}}</td><td class="r">{{inr .Amount}}</td></tr>{{end}}</tbody></table></div>{{end}}
<div class="net"><span>Net pay for {{.Period.Format "January 2006"}}</span><b>{{inr .Net}}</b></div>
<footer><div>Powered by <b>Digitory</b> · digitory.com</div><div>Computer-generated payslip — no signature required</div></footer>
</div></body></html>`))

func (s *Server) payslipHTML(w http.ResponseWriter, r *http.Request) {
	var raw []byte
	err := s.DB.Tenant(r.Context(), tenantID(r), func(tx *sql.Tx) error {
		return tx.QueryRowContext(r.Context(), `SELECT row_to_json(t) FROM (`+payslipQuery+`) t`, r.PathValue("id")).Scan(&raw)
	})
	if err != nil {
		s.handleErr(w, err)
		return
	}
	var p struct {
		DaysInMonth                    int
		PayableDays, LopDays           float64
		OTMinutes                      int
		Earnings, Deductions, Employer []payroll.Line
		Gross, TotalDeductions, Net    int64
	}
	// row_to_json uses snake_case keys; map them.
	var m map[string]json.RawMessage
	json.Unmarshal(raw, &m)
	str := func(k string) string {
		var s string
		json.Unmarshal(m[k], &s)
		return s
	}
	json.Unmarshal(m["earnings"], &p.Earnings)
	json.Unmarshal(m["deductions"], &p.Deductions)
	json.Unmarshal(m["employer"], &p.Employer)
	json.Unmarshal(m["gross"], &p.Gross)
	json.Unmarshal(m["total_deductions"], &p.TotalDeductions)
	json.Unmarshal(m["net"], &p.Net)
	json.Unmarshal(m["days_in_month"], &p.DaysInMonth)
	json.Unmarshal(m["payable_days"], &p.PayableDays)
	json.Unmarshal(m["lop_days"], &p.LopDays)
	json.Unmarshal(m["ot_minutes"], &p.OTMinutes)
	doj, _ := time.Parse("2006-01-02", str("doj"))
	period, _ := time.Parse("2006-01-02", str("period"))
	v := PayslipView{
		Tenant: str("tenant"), LegalEntity: str("legal_entity"), PFCode: str("pf_establishment_code"),
		Code: str("code"), Name: str("name"), Designation: str("designation"), Department: str("department"),
		Outlet: str("outlet"), UAN: str("uan"), PAN: str("pan"), ESI: str("esi_ip_number"), Bank: str("bank_account"),
		IFSC: str("bank_ifsc"), Regime: str("tax_regime"), DOJ: doj, Period: period, DaysInMonth: p.DaysInMonth,
		PayableDays: p.PayableDays, LOPDays: p.LopDays, OTMinutes: p.OTMinutes, Earnings: p.Earnings,
		Deductions: p.Deductions, Employer: p.Employer, Gross: p.Gross, TotalDeductions: p.TotalDeductions, Net: p.Net,
		RunStatus: str("run_status"),
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := payslipTmpl.Execute(w, v); err != nil {
		s.Log.Error("payslip template", "err", err)
	}
}

// RenderPayslipHTML renders the branded payslip (used by the demo generator).
func RenderPayslipHTML(v PayslipView) string {
	var b strings.Builder
	_ = payslipTmpl.Execute(&b, v)
	return b.String()
}
