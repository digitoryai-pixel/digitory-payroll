package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/digitoryai-pixel/digitory-payroll/backend/internal/compliance"
	"github.com/digitoryai-pixel/digitory-payroll/backend/internal/exports"
	"github.com/digitoryai-pixel/digitory-payroll/backend/internal/payroll"
)

func (s *Server) createAdjustment(w http.ResponseWriter, r *http.Request) {
	var req struct {
		EmployeeID string `json:"employee_id"`
		Period     string `json:"period"`
		payroll.Adjustment
	}
	if err := readJSON(r, &req); err != nil {
		s.handleErr(w, err)
		return
	}
	s.run(w, r, 201, func(ctx context.Context, tx *sql.Tx) (any, error) {
		p, err := parseMonth(req.Period)
		if err != nil {
			return nil, err
		}
		return queryOneJSON(ctx, tx, `INSERT INTO payroll_adjustments(tenant_id,employee_id,period,kind,code,name,amount,taxable)
			VALUES (app_tenant(),$1,$2,$3,$4,$5,$6,$7) RETURNING *`,
			req.EmployeeID, p, req.Kind, req.Code, req.Name, req.Amount, req.Taxable)
	})
}

func (s *Server) listRuns(w http.ResponseWriter, r *http.Request) {
	s.run(w, r, 200, func(ctx context.Context, tx *sql.Tx) (any, error) {
		return queryJSON(ctx, tx, `SELECT r.id, r.period, r.status, r.totals, r.created_at, r.computed_at, r.locked_at,
			r.legal_entity_id, le.name AS legal_entity
			FROM payroll_runs r JOIN legal_entities le ON le.id=r.legal_entity_id ORDER BY r.period DESC, le.name`)
	})
}

func (s *Server) createRun(w http.ResponseWriter, r *http.Request) {
	var req struct {
		LegalEntityID string `json:"legal_entity_id"`
		Period        string `json:"period"`
	}
	if err := readJSON(r, &req); err != nil {
		s.handleErr(w, err)
		return
	}
	s.run(w, r, 201, func(ctx context.Context, tx *sql.Tx) (any, error) {
		p, err := parseMonth(req.Period)
		if err != nil {
			return nil, err
		}
		out, err := queryOneJSON(ctx, tx, `INSERT INTO payroll_runs(tenant_id, legal_entity_id, period) VALUES (app_tenant(),$1,$2) RETURNING *`, req.LegalEntityID, p)
		if err != nil {
			return nil, conflict("a run already exists for this legal entity and month")
		}
		return out, nil
	})
}

func (s *Server) getRun(w http.ResponseWriter, r *http.Request) {
	s.run(w, r, 200, func(ctx context.Context, tx *sql.Tx) (any, error) {
		return queryOneJSON(ctx, tx, `
			SELECT r.*, le.name AS legal_entity,
			  (SELECT coalesce(json_agg(x ORDER BY x.code), '[]') FROM (
			    SELECT p.id, p.employee_id, e.code, e.name, o.name AS outlet, e.designation, p.payable_days, p.lop_days, p.ot_minutes,
			           p.gross, p.total_deductions, p.net, p.earnings, p.deductions, p.employer
			    FROM payslips p JOIN employees e ON e.id=p.employee_id LEFT JOIN outlets o ON o.id=e.outlet_id
			    WHERE p.run_id=r.id) x) AS payslips
			FROM payroll_runs r JOIN legal_entities le ON le.id=r.legal_entity_id WHERE r.id=$1`, r.PathValue("id"))
	})
}

type runInfo struct {
	ID, LegalEntityID, Status string
	Period                    time.Time
	PFCovered, ESICovered     bool
}

func loadRun(ctx context.Context, tx *sql.Tx, id string) (runInfo, error) {
	var ri runInfo
	err := tx.QueryRowContext(ctx, `SELECT r.id, r.legal_entity_id, r.status, r.period, le.pf_covered, le.esi_covered
		FROM payroll_runs r JOIN legal_entities le ON le.id=r.legal_entity_id WHERE r.id=$1 FOR UPDATE OF r`, id).
		Scan(&ri.ID, &ri.LegalEntityID, &ri.Status, &ri.Period, &ri.PFCovered, &ri.ESICovered)
	if err == sql.ErrNoRows {
		return ri, notFound("payroll run not found")
	}
	return ri, err
}

func (s *Server) computeRun(w http.ResponseWriter, r *http.Request) {
	s.run(w, r, 200, func(ctx context.Context, tx *sql.Tx) (any, error) {
		run, err := loadRun(ctx, tx, r.PathValue("id"))
		if err != nil {
			return nil, err
		}
		if run.Status == "locked" || run.Status == "paid" {
			return nil, conflict("run is locked")
		}
		n, err := ComputeRun(ctx, tx, run)
		if err != nil {
			return nil, err
		}
		audit(ctx, tx, "api", "compute", "payroll_run", run.ID, map[string]int{"payslips": n})
		return queryOneJSON(ctx, tx, `SELECT id, period, status, totals FROM payroll_runs WHERE id=$1`, run.ID)
	})
}

type empRow struct {
	ID, Code, Gender, Regime string
	OutletID, State          sql.NullString
	DOB, DOL                 sql.NullTime
	DOJ                      time.Time
	PFApp, PFActual, EPS     bool
	ESIApp, PwD, OTElig      bool
	OldDeds                  int64
}

// ComputeRun builds payslips for every eligible employee of the run's legal entity.
func ComputeRun(ctx context.Context, tx *sql.Tx, run runInfo) (int, error) {
	start := run.Period
	days := payroll.DaysIn(start)
	end := start.AddDate(0, 0, days-1)
	tyStart := compliance.TaxYearStart(start)
	settings := payroll.DefaultSettings()
	settings.PFCovered, settings.ESICovered = run.PFCovered, run.ESICovered

	rows, err := tx.QueryContext(ctx, `
		SELECT e.id, e.code, coalesce(e.gender,'M'), e.tax_regime, e.outlet_id,
		       coalesce(o.state_code, le.state_code), e.dob, e.dol, e.doj,
		       e.pf_applicable, e.pf_on_actual_wages, e.eps_eligible, e.esi_applicable, e.is_pwd, e.old_regime_deductions_annual, e.ot_eligible
		FROM employees e
		JOIN legal_entities le ON le.id = e.legal_entity_id
		LEFT JOIN outlets o ON o.id = e.outlet_id
		WHERE e.legal_entity_id=$1 AND e.doj <= $3 AND (e.dol IS NULL OR e.dol >= $2)`, run.LegalEntityID, start, end)
	if err != nil {
		return 0, err
	}
	var emps []empRow
	for rows.Next() {
		var e empRow
		if err := rows.Scan(&e.ID, &e.Code, &e.Gender, &e.Regime, &e.OutletID, &e.State, &e.DOB, &e.DOL, &e.DOJ,
			&e.PFApp, &e.PFActual, &e.EPS, &e.ESIApp, &e.PwD, &e.OldDeds, &e.OTElig); err != nil {
			rows.Close()
			return 0, err
		}
		emps = append(emps, e)
	}
	rows.Close()

	if _, err := tx.ExecContext(ctx, `DELETE FROM payslips WHERE run_id=$1`, run.ID); err != nil {
		return 0, err
	}
	var skipped []string
	var totGross, totNet, totDed, totER int64
	count := 0
	for _, e := range emps {
		var compsRaw []byte
		err := tx.QueryRowContext(ctx, `SELECT components FROM salary_structures WHERE employee_id=$1 AND effective_from <= $2
			ORDER BY effective_from DESC LIMIT 1`, e.ID, end).Scan(&compsRaw)
		if err != nil {
			skipped = append(skipped, e.Code+": no salary structure")
			continue
		}
		var comps []payroll.Component
		if err := json.Unmarshal(compsRaw, &comps); err != nil {
			return 0, err
		}

		// Attendance → payable days. Untracked days count as paid; A = LOP, HD = half LOP.
		var absent, half float64
		var ot int
		if err := tx.QueryRowContext(ctx, `SELECT
			  coalesce(sum(CASE WHEN status='A' THEN 1 ELSE 0 END),0)::float8,
			  coalesce(sum(CASE WHEN status='HD' THEN 1 ELSE 0 END),0)::float8,
			  coalesce(sum(ot_minutes),0)::int
			FROM attendance_days WHERE employee_id=$1 AND work_date BETWEEN $2 AND $3`, e.ID, start, end).Scan(&absent, &half, &ot); err != nil {
			return 0, err
		}
		employed := daysEmployed(start, e.DOJ, e.DOL)
		payable := float64(employed) - absent - half*0.5
		if payable < 0 {
			payable = 0
		}

		var svc int64
		_ = tx.QueryRowContext(ctx, `SELECT coalesce(sum(a.amount),0) FROM service_charge_allocations a
			JOIN service_charge_pools p ON p.id=a.pool_id WHERE a.employee_id=$1 AND p.period=$2 AND p.status <> 'open'`, e.ID, start).Scan(&svc)

		var adjs []payroll.Adjustment
		ar, err := tx.QueryContext(ctx, `SELECT kind, code, name, amount, taxable FROM payroll_adjustments WHERE employee_id=$1 AND period=$2`, e.ID, start)
		if err != nil {
			return 0, err
		}
		for ar.Next() {
			var a payroll.Adjustment
			ar.Scan(&a.Kind, &a.Code, &a.Name, &a.Amount, &a.Taxable)
			adjs = append(adjs, a)
		}
		ar.Close()

		// Year-to-date from earlier months' payslips in this tax year.
		var grossYTD, tdsYTD, ptYTD int64
		var esiEarlier bool
		cpStart := esiContributionPeriodStart(start)
		_ = tx.QueryRowContext(ctx, `SELECT
			  coalesce(sum((p.statutory->>'taxable_gross')::bigint),0),
			  coalesce(sum((p.statutory->'tds'->>'this_month')::bigint),0),
			  coalesce(sum((p.statutory->>'pt')::bigint),0),
			  coalesce(bool_or(r.period >= $4 AND (p.statutory->'esi'->>'covered')::boolean), false)
			FROM payslips p JOIN payroll_runs r ON r.id=p.run_id
			WHERE p.employee_id=$1 AND r.period >= $2 AND r.period < $3`, e.ID, tyStart, start, cpStart).
			Scan(&grossYTD, &tdsYTD, &ptYTD, &esiEarlier)

		in := payroll.Input{
			PeriodStart: start, Settings: settings,
			Gender: e.Gender, WorkState: e.State.String,
			PFApplicable: e.PFApp, PFOnActual: e.PFActual, EPSEligible: e.EPS,
			ESIApplicable: e.ESIApp, ESIContinuing: esiEarlier, IsPwD: e.PwD, OTEligible: e.OTElig,
			TaxRegime: e.Regime, OldRegimeDeds: e.OldDeds,
			Components: comps, PayableDays: payable, OTMinutes: ot, ServiceCharge: svc, Adjustments: adjs,
			TaxableGrossYTD: grossYTD, TDSYTD: tdsYTD, PTYTD: ptYTD,
		}
		if e.DOB.Valid {
			in.DOB = e.DOB.Time
		}
		ps := payroll.Compute(in)
		earn, _ := json.Marshal(ps.Earnings)
		ded, _ := json.Marshal(nonNil(ps.Deductions))
		er, _ := json.Marshal(nonNil(ps.Employer))
		st, _ := json.Marshal(ps.Statutory)
		if _, err := tx.ExecContext(ctx, `INSERT INTO payslips(tenant_id,run_id,employee_id,days_in_month,payable_days,lop_days,ot_minutes,
			earnings,deductions,employer,statutory,gross,total_deductions,net)
			VALUES (app_tenant(),$1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13)`,
			run.ID, e.ID, ps.DaysInMonth, ps.PayableDays, ps.LOPDays, ps.OTMinutes, earn, ded, er, st, ps.Gross, ps.TotalDeductions, ps.Net); err != nil {
			return 0, err
		}
		totGross += ps.Gross
		totNet += ps.Net
		totDed += ps.TotalDeductions
		for _, l := range ps.Employer {
			totER += l.Amount
		}
		count++
	}
	totals, _ := json.Marshal(map[string]any{
		"employees": count, "gross": totGross, "deductions": totDed, "net": totNet,
		"employer_cost": totGross + totER, "skipped": nonNilS(skipped),
	})
	_, err = tx.ExecContext(ctx, `UPDATE payroll_runs SET status='computed', totals=$2, computed_at=now() WHERE id=$1`, run.ID, totals)
	return count, err
}

func nonNil(l []payroll.Line) []payroll.Line {
	if l == nil {
		return []payroll.Line{}
	}
	return l
}
func nonNilS(l []string) []string {
	if l == nil {
		return []string{}
	}
	return l
}

// ESI contribution periods: 1 Apr–30 Sep and 1 Oct–31 Mar.
func esiContributionPeriodStart(d time.Time) time.Time {
	switch {
	case d.Month() >= time.April && d.Month() <= time.September:
		return time.Date(d.Year(), time.April, 1, 0, 0, 0, 0, time.UTC)
	case d.Month() >= time.October:
		return time.Date(d.Year(), time.October, 1, 0, 0, 0, 0, time.UTC)
	default:
		return time.Date(d.Year()-1, time.October, 1, 0, 0, 0, 0, time.UTC)
	}
}

func (s *Server) lockRun(w http.ResponseWriter, r *http.Request) {
	s.run(w, r, 200, func(ctx context.Context, tx *sql.Tx) (any, error) {
		run, err := loadRun(ctx, tx, r.PathValue("id"))
		if err != nil {
			return nil, err
		}
		if run.Status != "computed" {
			return nil, conflict("only a computed run can be locked")
		}
		if _, err := tx.ExecContext(ctx, `UPDATE payroll_runs SET status='locked', locked_at=now() WHERE id=$1`, run.ID); err != nil {
			return nil, err
		}
		// Service-charge pools included in this run are now paid out.
		tx.ExecContext(ctx, `UPDATE service_charge_pools p SET status='paid' WHERE p.period=$1 AND p.status='distributed'
			AND EXISTS (SELECT 1 FROM outlets o WHERE o.id=p.outlet_id AND o.legal_entity_id=$2)`, run.Period, run.LegalEntityID)
		audit(ctx, tx, "api", "lock", "payroll_run", run.ID, nil)
		return queryOneJSON(ctx, tx, `SELECT id, period, status, totals, locked_at FROM payroll_runs WHERE id=$1`, run.ID)
	})
}

// ---------------------------------------------------------------------------
// Exports
// ---------------------------------------------------------------------------

func exportRows(ctx context.Context, tx *sql.Tx, runID string) ([]exports.Row, error) {
	rows, err := tx.QueryContext(ctx, `
		SELECT e.code, e.name, coalesce(e.uan,''), coalesce(e.esi_ip_number,''), coalesce(e.bank_account,''), coalesce(e.bank_ifsc,''),
		       p.gross, p.net, p.lop_days::float8, p.payable_days::float8, p.statutory, p.deductions
		FROM payslips p JOIN employees e ON e.id=p.employee_id WHERE p.run_id=$1 ORDER BY e.code`, runID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []exports.Row
	for rows.Next() {
		var x exports.Row
		var stRaw, dedRaw []byte
		if err := rows.Scan(&x.EmployeeCode, &x.Name, &x.UAN, &x.ESIIP, &x.BankAccount, &x.IFSC, &x.Gross, &x.Net,
			&x.NCPDays, &x.PayableDays, &stRaw, &dedRaw); err != nil {
			return nil, err
		}
		var st payroll.Statutory
		var deds []payroll.Line
		json.Unmarshal(stRaw, &st)
		json.Unmarshal(dedRaw, &deds)
		x.PFWages, x.EPSWages, x.EDLIWages = st.PF.PFWages, st.PF.EPSWages, st.PF.EDLIWages
		x.PFEmployee, x.EPSEmployer, x.EPFEmployer = st.PF.Employee, st.PF.EmployerEPS, st.PF.EmployerEPF
		x.EDLIEmployer, x.PFAdmin = st.PF.EmployerEDLI, st.PF.AdminCharges
		x.ESIWages, x.ESIEmployee, x.ESIEmployer = st.ESI.Wages, st.ESI.Employee, st.ESI.Employer
		x.PT, x.TDS, x.LWFEmployee, x.LWFEmployer = st.PT, st.TDS.ThisMonth, st.LWFEmployee, st.LWFEmployer
		for _, d := range deds {
			switch d.Code {
			case "PF", "ESI", "PT", "TDS", "LWF":
			default:
				x.OtherDeds += d.Amount
			}
		}
		out = append(out, x)
	}
	return out, nil
}

func (s *Server) exportRun(w http.ResponseWriter, r *http.Request) {
	kind := r.PathValue("kind")
	var body []byte
	var ctype, fname string
	err := s.DB.Tenant(r.Context(), tenantID(r), func(tx *sql.Tx) error {
		run, err := loadRun(r.Context(), tx, r.PathValue("id"))
		if err != nil {
			return err
		}
		if run.Status == "draft" {
			return conflict("compute the run first")
		}
		rows, err := exportRows(r.Context(), tx, run.ID)
		if err != nil {
			return err
		}
		month := run.Period.Format("2006-01")
		switch kind {
		case "ecr":
			body, ctype, fname = exports.ECR(rows), "text/plain", "ECR_"+month+".txt"
		case "esic":
			body, ctype, fname = exports.ESIC(rows), "text/csv", "ESIC_"+month+".csv"
		case "bank":
			body, ctype, fname = exports.BankCSV(rows, "Salary "+run.Period.Format("Jan 2006")), "text/csv", "Bank_Transfer_"+month+".csv"
		case "journal":
			body, _ = json.Marshal(map[string]any{"period": month, "lines": exports.Journal(rows)})
			ctype, fname = "application/json", "Payroll_Journal_"+month+".json"
		default:
			return badRequest("kind must be ecr | esic | bank | journal")
		}
		return nil
	})
	if err != nil {
		s.handleErr(w, err)
		return
	}
	w.Header().Set("Content-Type", ctype)
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, fname))
	w.Write(body)
}

func (s *Server) getPayslip(w http.ResponseWriter, r *http.Request) {
	s.run(w, r, 200, func(ctx context.Context, tx *sql.Tx) (any, error) {
		return queryOneJSON(ctx, tx, payslipQuery, r.PathValue("id"))
	})
}

const payslipQuery = `
	SELECT p.*, r.period, r.status AS run_status, e.code, e.name, e.designation, e.department, e.doj, e.uan, e.pan,
	       e.esi_ip_number, e.bank_account, e.bank_ifsc, e.tax_regime, o.name AS outlet, le.name AS legal_entity,
	       le.pf_establishment_code, t.name AS tenant
	FROM payslips p
	JOIN payroll_runs r ON r.id=p.run_id
	JOIN employees e ON e.id=p.employee_id
	JOIN legal_entities le ON le.id=r.legal_entity_id
	JOIN tenants t ON t.id=p.tenant_id
	LEFT JOIN outlets o ON o.id=e.outlet_id
	WHERE p.id=$1`
