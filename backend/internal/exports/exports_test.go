package exports

import (
	"strings"
	"testing"
)

func TestJournalBalances(t *testing.T) {
	rows := []Row{{Gross: 1800000, PFEmployee: 108000, EPFEmployer: 33000, EPSEmployer: 75000, EDLIEmployer: 4500,
		PFAdmin: 4500, ESIEmployee: 13500, ESIEmployer: 58500, Net: 1678500}}
	var dr, cr int64
	for _, l := range Journal(rows) {
		dr += l.Debit
		cr += l.Credit
	}
	if dr != cr {
		t.Fatalf("unbalanced dr %d cr %d", dr, cr)
	}
}

func TestECRLine(t *testing.T) {
	out := string(ECR([]Row{{UAN: "100200300400", Name: "Ravi K", Gross: 1800000, PFWages: 900000, EPSWages: 900000,
		EDLIWages: 900000, PFEmployee: 108000, EPSEmployer: 74970, EPFEmployer: 33030, NCPDays: 2}}))
	want := "100200300400#~#RAVI K#~#18000#~#9000#~#9000#~#9000#~#1080#~#750#~#330#~#2#~#0\n"
	if out != want {
		t.Fatalf("got %q", out)
	}
	if !strings.Contains(string(BankCSV([]Row{{Name: "A", Net: 12345}}, "Salary")), "123.45") {
		t.Fatal("bank csv amount")
	}
}
