package api

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/digitoryai-pixel/digitory-payroll/backend/internal/auth"
	"github.com/digitoryai-pixel/digitory-payroll/backend/internal/payroll"
)

func TestINRFormatting(t *testing.T) {
	cases := map[int64]string{0: "₹0.00", 12345: "₹123.45", 123456700: "₹12,34,567.00", 100000000: "₹10,00,000.00", 99900: "₹999.00"}
	for in, want := range cases {
		if got := inr(in); got != want {
			t.Errorf("inr(%d) = %s want %s", in, got, want)
		}
	}
}

func TestPayslipTemplate(t *testing.T) {
	var buf bytes.Buffer
	err := payslipTmpl.Execute(&buf, PayslipView{
		Name: "Ravi", Code: "E001", Period: time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC), Bank: "123456789012",
		Earnings: []payroll.Line{{Code: "BASIC", Name: "Basic", Amount: 900000}}, Gross: 900000, Net: 800000, RunStatus: "computed",
	})
	if err != nil {
		t.Fatal(err)
	}
	html := buf.String()
	for _, want := range []string{"November 2026", "DRAFT", "₹9,000.00", "••••••••9012", "data:image/png;base64,"} {
		if !strings.Contains(html, want) {
			t.Errorf("payslip missing %q", want)
		}
	}
}

func TestWebhookSignature(t *testing.T) {
	body := []byte(`{"id":"evt_1"}`)
	sig := auth.Sign("whsec_x", body)
	if !auth.VerifySignature("whsec_x", body, sig) || auth.VerifySignature("whsec_y", body, sig) {
		t.Fatal("signature check")
	}
}

func TestDefaultStructureMeetsWageRule(t *testing.T) {
	var basic, total int64
	for _, c := range DefaultStructure(1800000) {
		total += c.Monthly
		if c.IsWage {
			basic += c.Monthly
		}
	}
	if total != 1800000 || basic*2 < total {
		t.Fatalf("basic %d total %d", basic, total)
	}
}
