// Package exports renders statutory and banking files from computed payslips:
// EPFO ECR v2 text, ESIC monthly contribution CSV, bank salary-transfer CSV
// and the accounting journal that Digitory pushes to Tally.
package exports

import (
	"bytes"
	"encoding/csv"
	"fmt"
	"math"
	"strings"
)

type Row struct {
	EmployeeCode string
	Name         string
	UAN          string
	ESIIP        string
	BankAccount  string
	IFSC         string
	Gross        int64
	Net          int64
	PFWages      int64
	EPSWages     int64
	EDLIWages    int64
	PFEmployee   int64
	EPSEmployer  int64
	EPFEmployer  int64
	EDLIEmployer int64
	PFAdmin      int64
	ESIWages     int64
	ESIEmployee  int64
	ESIEmployer  int64
	PT           int64
	TDS          int64
	LWFEmployee  int64
	LWFEmployer  int64
	OtherDeds    int64
	NCPDays      float64 // loss-of-pay days
	PayableDays  float64
}

func rupees(p int64) int64 { return int64(math.Round(float64(p) / 100)) }

// ECR builds the EPFO Electronic Challan-cum-Return text file (#~# separated).
func ECR(rows []Row) []byte {
	var b strings.Builder
	for _, r := range rows {
		if r.UAN == "" || r.PFEmployee == 0 {
			continue
		}
		fmt.Fprintf(&b, "%s#~#%s#~#%d#~#%d#~#%d#~#%d#~#%d#~#%d#~#%d#~#%d#~#0\n",
			r.UAN, strings.ToUpper(r.Name), rupees(r.Gross), rupees(r.PFWages), rupees(r.EPSWages),
			rupees(r.EDLIWages), rupees(r.PFEmployee), rupees(r.EPSEmployer), rupees(r.EPFEmployer),
			int64(math.Round(r.NCPDays)))
	}
	return []byte(b.String())
}

// ESIC monthly contribution upload (IP number, name, days, wages).
func ESIC(rows []Row) []byte {
	var buf bytes.Buffer
	w := csv.NewWriter(&buf)
	_ = w.Write([]string{"IP Number", "IP Name", "No of Days for which wages paid", "Total Monthly Wages", "Reason Code for Zero working days", "Last Working Day"})
	for _, r := range rows {
		if r.ESIWages == 0 {
			continue
		}
		_ = w.Write([]string{r.ESIIP, r.Name, fmt.Sprintf("%g", r.PayableDays), fmt.Sprint(rupees(r.ESIWages)), "", ""})
	}
	w.Flush()
	return buf.Bytes()
}

// BankCSV is a generic bulk NEFT/IMPS upload; most Indian corporate banking
// portals accept this column set (bank-specific templates can be added).
func BankCSV(rows []Row, narration string) []byte {
	var buf bytes.Buffer
	w := csv.NewWriter(&buf)
	_ = w.Write([]string{"Employee Code", "Beneficiary Name", "Account Number", "IFSC", "Amount", "Narration"})
	for _, r := range rows {
		if r.Net <= 0 {
			continue
		}
		_ = w.Write([]string{r.EmployeeCode, r.Name, r.BankAccount, r.IFSC, fmt.Sprintf("%.2f", float64(r.Net)/100), narration})
	}
	w.Flush()
	return buf.Bytes()
}

type JournalLine struct {
	Ledger string `json:"ledger"`
	Debit  int64  `json:"debit"`
	Credit int64  `json:"credit"`
}

// Journal is the month's payroll accounting entry (balanced), ready for the
// Digitory → Tally connector.
func Journal(rows []Row) []JournalLine {
	var gross, pfEE, pfER, admin, esiEE, esiER, pt, tds, lwfEE, lwfER, other, net int64
	for _, r := range rows {
		gross += r.Gross
		pfEE += r.PFEmployee
		pfER += r.EPFEmployer + r.EPSEmployer + r.EDLIEmployer
		admin += r.PFAdmin
		esiEE += r.ESIEmployee
		esiER += r.ESIEmployer
		pt += r.PT
		tds += r.TDS
		lwfEE += r.LWFEmployee
		lwfER += r.LWFEmployer
		other += r.OtherDeds
		net += r.Net
	}
	lines := []JournalLine{
		{Ledger: "Salaries & Wages", Debit: gross},
		{Ledger: "Employer PF Contribution", Debit: pfER + admin},
		{Ledger: "Employer ESI Contribution", Debit: esiER},
		{Ledger: "Employer LWF Contribution", Debit: lwfER},
		{Ledger: "PF Payable", Credit: pfEE + pfER + admin},
		{Ledger: "ESI Payable", Credit: esiEE + esiER},
		{Ledger: "Professional Tax Payable", Credit: pt},
		{Ledger: "TDS on Salary Payable", Credit: tds},
		{Ledger: "LWF Payable", Credit: lwfEE + lwfER},
		{Ledger: "Other Salary Recoveries", Credit: other},
		{Ledger: "Salary Payable", Credit: net},
	}
	out := lines[:0]
	for _, l := range lines {
		if l.Debit != 0 || l.Credit != 0 {
			out = append(out, l)
		}
	}
	return out
}
