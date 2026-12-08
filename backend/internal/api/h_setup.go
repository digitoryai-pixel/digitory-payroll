package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"time"

	"github.com/digitoryai-pixel/digitory-payroll/backend/internal/auth"
	"github.com/digitoryai-pixel/digitory-payroll/backend/internal/payroll"
)

// ---------------------------------------------------------------------------
// Tenant provisioning (called by Digitory backoffice)
// ---------------------------------------------------------------------------

type createTenantReq struct {
	Name              string          `json:"name"`
	DigitoryAccountID string          `json:"digitory_account_id"`
	Settings          json.RawMessage `json:"settings"`
}

func (s *Server) createTenant(w http.ResponseWriter, r *http.Request) {
	var req createTenantReq
	if err := readJSON(r, &req); err != nil {
		s.handleErr(w, err)
		return
	}
	if req.Name == "" {
		fail(w, 400, "name required")
		return
	}
	if len(req.Settings) == 0 {
		req.Settings = json.RawMessage(`{"timezone":"Asia/Kolkata","min_face_score":0.8}`)
	}
	key, prefix, hash := auth.NewAPIKey()
	secret := auth.NewSecret()
	var id string
	err := s.DB.Platform(r.Context(), func(tx *sql.Tx) error {
		if err := tx.QueryRowContext(r.Context(),
			`INSERT INTO tenants(name, digitory_account_id, webhook_secret, settings) VALUES ($1,$2,$3,$4) RETURNING id`,
			req.Name, nullStr(req.DigitoryAccountID), secret, []byte(req.Settings)).Scan(&id); err != nil {
			return conflict("tenant already exists for this Digitory account")
		}
		_, err := tx.ExecContext(r.Context(),
			`INSERT INTO api_keys(tenant_id, name, prefix, key_hash) VALUES ($1,'default',$2,$3)`, id, prefix, hash)
		return err
	})
	if err != nil {
		s.handleErr(w, err)
		return
	}
	writeJSON(w, 201, map[string]string{
		"tenant_id": id, "api_key": key, "webhook_secret": secret,
		"note": "Store api_key and webhook_secret now; they are not shown again.",
	})
}

func (s *Server) me(w http.ResponseWriter, r *http.Request) {
	s.run(w, r, 200, func(ctx context.Context, tx *sql.Tx) (any, error) {
		return queryOneJSON(ctx, tx, `SELECT id, name, digitory_account_id, settings FROM tenants WHERE id = app_tenant()`)
	})
}

func (s *Server) dashboard(w http.ResponseWriter, r *http.Request) {
	s.run(w, r, 200, func(ctx context.Context, tx *sql.Tx) (any, error) {
		return queryOneJSON(ctx, tx, `
		SELECT
		  (SELECT count(*) FROM employees WHERE status <> 'exited') AS headcount,
		  (SELECT count(*) FROM outlets WHERE active) AS outlets,
		  (SELECT count(*) FROM attendance_days WHERE work_date = (now() AT TIME ZONE 'Asia/Kolkata')::date AND status IN ('P','HD')) AS present_today,
		  (SELECT count(*) FROM punches WHERE cardinality(flags) > 0 AND punched_at > now() - interval '7 days') AS flagged_punches_7d,
		  (SELECT row_to_json(x) FROM (SELECT id, period, status, totals FROM payroll_runs ORDER BY period DESC, created_at DESC LIMIT 1) x) AS latest_run,
		  (SELECT coalesce(json_agg(x), '[]') FROM (
		      SELECT o.name AS outlet, count(e.id) AS headcount
		      FROM outlets o LEFT JOIN employees e ON e.outlet_id = o.id AND e.status <> 'exited'
		      GROUP BY o.name ORDER BY o.name) x) AS by_outlet`)
	})
}

// ---------------------------------------------------------------------------
// Legal entities & outlets
// ---------------------------------------------------------------------------

type legalEntityReq struct {
	Name                string `json:"name"`
	PAN                 string `json:"pan"`
	TAN                 string `json:"tan"`
	PFEstablishmentCode string `json:"pf_establishment_code"`
	ESIEmployerCode     string `json:"esi_employer_code"`
	StateCode           string `json:"state_code"`
	PFCovered           *bool  `json:"pf_covered"`
	ESICovered          *bool  `json:"esi_covered"`
}

func boolOr(b *bool, def bool) bool {
	if b == nil {
		return def
	}
	return *b
}

func (s *Server) createLegalEntity(w http.ResponseWriter, r *http.Request) {
	var req legalEntityReq
	if err := readJSON(r, &req); err != nil {
		s.handleErr(w, err)
		return
	}
	s.run(w, r, 201, func(ctx context.Context, tx *sql.Tx) (any, error) {
		if req.Name == "" || req.StateCode == "" {
			return nil, badRequest("name and state_code required")
		}
		return queryOneJSON(ctx, tx, `INSERT INTO legal_entities(tenant_id,name,pan,tan,pf_establishment_code,esi_employer_code,state_code,pf_covered,esi_covered)
			VALUES (app_tenant(),$1,$2,$3,$4,$5,$6,$7,$8) RETURNING *`,
			req.Name, nullStr(req.PAN), nullStr(req.TAN), nullStr(req.PFEstablishmentCode), nullStr(req.ESIEmployerCode),
			req.StateCode, boolOr(req.PFCovered, true), boolOr(req.ESICovered, true))
	})
}

type outletReq struct {
	Name             string   `json:"name"`
	LegalEntityID    string   `json:"legal_entity_id"`
	City             string   `json:"city"`
	StateCode        string   `json:"state_code"`
	DigitoryOutletID string   `json:"digitory_outlet_id"`
	GeoLat           *float64 `json:"geo_lat"`
	GeoLng           *float64 `json:"geo_lng"`
	GeoRadiusM       *int     `json:"geo_radius_m"`
}

func upsertOutlet(ctx context.Context, tx *sql.Tx, req outletReq) (json.RawMessage, error) {
	if req.Name == "" || req.StateCode == "" {
		return nil, badRequest("name and state_code required")
	}
	radius := 150
	if req.GeoRadiusM != nil {
		radius = *req.GeoRadiusM
	}
	if req.DigitoryOutletID != "" {
		return queryOneJSON(ctx, tx, `INSERT INTO outlets(tenant_id,legal_entity_id,name,city,state_code,digitory_outlet_id,geo_lat,geo_lng,geo_radius_m)
			VALUES (app_tenant(),$1,$2,$3,$4,$5,$6,$7,$8)
			ON CONFLICT (tenant_id, digitory_outlet_id) DO UPDATE SET
			  name=EXCLUDED.name, city=EXCLUDED.city, state_code=EXCLUDED.state_code,
			  legal_entity_id=coalesce(EXCLUDED.legal_entity_id, outlets.legal_entity_id),
			  geo_lat=coalesce(EXCLUDED.geo_lat, outlets.geo_lat), geo_lng=coalesce(EXCLUDED.geo_lng, outlets.geo_lng),
			  geo_radius_m=EXCLUDED.geo_radius_m
			RETURNING *`,
			nullStr(req.LegalEntityID), req.Name, nullStr(req.City), req.StateCode, req.DigitoryOutletID, req.GeoLat, req.GeoLng, radius)
	}
	return queryOneJSON(ctx, tx, `INSERT INTO outlets(tenant_id,legal_entity_id,name,city,state_code,geo_lat,geo_lng,geo_radius_m)
		VALUES (app_tenant(),$1,$2,$3,$4,$5,$6,$7) RETURNING *`,
		nullStr(req.LegalEntityID), req.Name, nullStr(req.City), req.StateCode, req.GeoLat, req.GeoLng, radius)
}

func (s *Server) createOutlet(w http.ResponseWriter, r *http.Request) {
	var req outletReq
	if err := readJSON(r, &req); err != nil {
		s.handleErr(w, err)
		return
	}
	s.run(w, r, 201, func(ctx context.Context, tx *sql.Tx) (any, error) { return upsertOutlet(ctx, tx, req) })
}

// ---------------------------------------------------------------------------
// Employees
// ---------------------------------------------------------------------------

type employeeReq struct {
	LegalEntityID   string `json:"legal_entity_id"`
	OutletID        string `json:"outlet_id"`
	Code            string `json:"code"`
	Name            string `json:"name"`
	Gender          string `json:"gender"`
	DOB             string `json:"dob"`
	DOJ             string `json:"doj"`
	DOL             string `json:"dol"`
	Designation     string `json:"designation"`
	Department      string `json:"department"`
	Grade           string `json:"grade"`
	Mobile          string `json:"mobile"`
	Email           string `json:"email"`
	PAN             string `json:"pan"`
	UAN             string `json:"uan"`
	ESIIPNumber     string `json:"esi_ip_number"`
	BankAccount     string `json:"bank_account"`
	BankIFSC        string `json:"bank_ifsc"`
	TaxRegime       string `json:"tax_regime"`
	PFApplicable    *bool  `json:"pf_applicable"`
	PFOnActualWages *bool  `json:"pf_on_actual_wages"`
	EPSEligible     *bool  `json:"eps_eligible"`
	ESIApplicable   *bool  `json:"esi_applicable"`
	IsPwD           *bool  `json:"is_pwd"`
	OTEligible      *bool  `json:"ot_eligible"`
	DigitoryStaffID string `json:"digitory_staff_id"`
	FaceTemplateRef string `json:"face_template_ref"`
}

const employeeCols = `tenant_id,legal_entity_id,outlet_id,code,name,gender,dob,doj,dol,designation,department,grade,mobile,email,pan,uan,
	esi_ip_number,bank_account,bank_ifsc,tax_regime,pf_applicable,pf_on_actual_wages,eps_eligible,esi_applicable,is_pwd,digitory_staff_id,face_template_ref,ot_eligible`

func employeeArgs(e employeeReq) []any {
	regime := e.TaxRegime
	if regime == "" {
		regime = "new"
	}
	return []any{nullStr(e.LegalEntityID), nullStr(e.OutletID), e.Code, e.Name, nullStr(e.Gender), nullStr(e.DOB), e.DOJ, nullStr(e.DOL),
		nullStr(e.Designation), nullStr(e.Department), nullStr(e.Grade), nullStr(e.Mobile), nullStr(e.Email), nullStr(e.PAN), nullStr(e.UAN),
		nullStr(e.ESIIPNumber), nullStr(e.BankAccount), nullStr(e.BankIFSC), regime,
		boolOr(e.PFApplicable, true), boolOr(e.PFOnActualWages, false), boolOr(e.EPSEligible, true), boolOr(e.ESIApplicable, true),
		boolOr(e.IsPwD, false), nullStr(e.DigitoryStaffID), nullStr(e.FaceTemplateRef), boolOr(e.OTEligible, true)}
}

const employeeValues = `(app_tenant(),$1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,$22,$23,$24,$25,$26,$27)`

func validateEmployee(e employeeReq) error {
	if e.Code == "" || e.Name == "" || e.DOJ == "" {
		return badRequest("code, name and doj required")
	}
	if _, err := time.Parse("2006-01-02", e.DOJ); err != nil {
		return badRequest("doj must be YYYY-MM-DD")
	}
	return nil
}

func (s *Server) createEmployee(w http.ResponseWriter, r *http.Request) {
	var req employeeReq
	if err := readJSON(r, &req); err != nil {
		s.handleErr(w, err)
		return
	}
	s.run(w, r, 201, func(ctx context.Context, tx *sql.Tx) (any, error) {
		if err := validateEmployee(req); err != nil {
			return nil, err
		}
		out, err := queryOneJSON(ctx, tx, `INSERT INTO employees(`+employeeCols+`) VALUES `+employeeValues+` RETURNING *`, employeeArgs(req)...)
		if err != nil {
			return nil, conflict("employee code or Digitory staff id already exists: " + err.Error())
		}
		audit(ctx, tx, "api", "create", "employee", req.Code, nil)
		return out, nil
	})
}

// upsertStaff is used by the Digitory webhook: keyed on digitory_staff_id.
func upsertStaff(ctx context.Context, tx *sql.Tx, e employeeReq) error {
	if err := validateEmployee(e); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO employees(`+employeeCols+`) VALUES `+employeeValues+`
		ON CONFLICT (tenant_id, digitory_staff_id) DO UPDATE SET
		  name=EXCLUDED.name, outlet_id=coalesce(EXCLUDED.outlet_id, employees.outlet_id),
		  legal_entity_id=coalesce(EXCLUDED.legal_entity_id, employees.legal_entity_id),
		  designation=EXCLUDED.designation, department=EXCLUDED.department, grade=EXCLUDED.grade,
		  mobile=EXCLUDED.mobile, email=EXCLUDED.email, gender=coalesce(EXCLUDED.gender, employees.gender),
		  dol=EXCLUDED.dol, updated_at=now()`, employeeArgs(e)...)
	return err
}

func (s *Server) listEmployees(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	s.run(w, r, 200, func(ctx context.Context, tx *sql.Tx) (any, error) {
		return queryJSON(ctx, tx, `
			SELECT e.id, e.code, e.name, e.designation, e.department, e.grade, e.status, e.doj, e.gender,
			       e.outlet_id, o.name AS outlet, e.legal_entity_id, e.uan, e.digitory_staff_id,
			       EXISTS (SELECT 1 FROM face_templates ft WHERE ft.employee_id = e.id) AS face_enrolled,
			       (SELECT sum((c->>'monthly')::bigint) FROM salary_structures ss, jsonb_array_elements(ss.components) c
			         WHERE ss.employee_id = e.id AND ss.effective_from = (SELECT max(effective_from) FROM salary_structures WHERE employee_id = e.id)) AS monthly_gross
			FROM employees e LEFT JOIN outlets o ON o.id = e.outlet_id
			WHERE ($1 = '' OR e.outlet_id::text = $1) AND ($2 = '' OR e.status = $2)
			  AND ($3 = '' OR e.name ILIKE '%'||$3||'%' OR e.code ILIKE '%'||$3||'%')
			ORDER BY e.code`, q.Get("outlet_id"), q.Get("status"), q.Get("q"))
	})
}

func (s *Server) getEmployee(w http.ResponseWriter, r *http.Request) {
	s.run(w, r, 200, func(ctx context.Context, tx *sql.Tx) (any, error) {
		return queryOneJSON(ctx, tx, `SELECT e.*, o.name AS outlet FROM employees e LEFT JOIN outlets o ON o.id=e.outlet_id WHERE e.id=$1`, r.PathValue("id"))
	})
}

// PATCH accepts any subset of mutable fields.
func (s *Server) patchEmployee(w http.ResponseWriter, r *http.Request) {
	var patch map[string]any
	if err := readJSON(r, &patch); err != nil {
		s.handleErr(w, err)
		return
	}
	allowed := map[string]bool{"outlet_id": true, "legal_entity_id": true, "name": true, "designation": true, "department": true,
		"grade": true, "mobile": true, "email": true, "pan": true, "uan": true, "esi_ip_number": true, "bank_account": true,
		"bank_ifsc": true, "tax_regime": true, "old_regime_deductions_annual": true, "pf_applicable": true,
		"pf_on_actual_wages": true, "eps_eligible": true, "esi_applicable": true, "is_pwd": true, "status": true,
		"dol": true, "gender": true, "dob": true, "face_template_ref": true, "ot_eligible": true}
	s.run(w, r, 200, func(ctx context.Context, tx *sql.Tx) (any, error) {
		for k := range patch {
			if !allowed[k] {
				return nil, badRequest("field not patchable: " + k)
			}
		}
		b, _ := json.Marshal(patch)
		// jsonb_populate_record merges the patch over the current row.
		res, err := tx.ExecContext(ctx, `
			UPDATE employees e SET
			  outlet_id=p.outlet_id, legal_entity_id=p.legal_entity_id, name=p.name, designation=p.designation,
			  department=p.department, grade=p.grade, mobile=p.mobile, email=p.email, pan=p.pan, uan=p.uan,
			  esi_ip_number=p.esi_ip_number, bank_account=p.bank_account, bank_ifsc=p.bank_ifsc, tax_regime=p.tax_regime,
			  old_regime_deductions_annual=p.old_regime_deductions_annual, pf_applicable=p.pf_applicable,
			  pf_on_actual_wages=p.pf_on_actual_wages, eps_eligible=p.eps_eligible, esi_applicable=p.esi_applicable,
			  is_pwd=p.is_pwd, ot_eligible=p.ot_eligible, status=p.status, dol=p.dol, gender=p.gender, dob=p.dob, face_template_ref=p.face_template_ref,
			  updated_at=now()
			FROM (SELECT (jsonb_populate_record(cur, $2::jsonb)).* FROM employees cur WHERE cur.id=$1) p
			WHERE e.id=$1`, r.PathValue("id"), b)
		if err != nil {
			return nil, badRequest(err.Error())
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return nil, notFound("employee not found")
		}
		audit(ctx, tx, "api", "update", "employee", r.PathValue("id"), patch)
		return queryOneJSON(ctx, tx, `SELECT * FROM employees WHERE id=$1`, r.PathValue("id"))
	})
}

// ---------------------------------------------------------------------------
// Salary structures
// ---------------------------------------------------------------------------

type salaryReq struct {
	EffectiveFrom string              `json:"effective_from"`
	Components    []payroll.Component `json:"components"`
	// Convenience: give only a monthly CTC-style gross and we split it into a
	// Code-on-Wages-compliant structure (Basic 50%, HRA 20%, Special 30%).
	MonthlyGross int64 `json:"monthly_gross"`
}

func DefaultStructure(gross int64) []payroll.Component {
	basic := gross * 50 / 100
	hra := gross * 20 / 100
	return []payroll.Component{
		{Code: "BASIC", Name: "Basic", Monthly: basic, IsWage: true},
		{Code: "HRA", Name: "House rent allowance", Monthly: hra},
		{Code: "SPL", Name: "Special allowance", Monthly: gross - basic - hra},
	}
}

func (s *Server) createSalaryStructure(w http.ResponseWriter, r *http.Request) {
	var req salaryReq
	if err := readJSON(r, &req); err != nil {
		s.handleErr(w, err)
		return
	}
	s.run(w, r, 201, func(ctx context.Context, tx *sql.Tx) (any, error) {
		if _, err := parseDate(req.EffectiveFrom); err != nil {
			return nil, err
		}
		if len(req.Components) == 0 {
			if req.MonthlyGross <= 0 {
				return nil, badRequest("components or monthly_gross (paise) required")
			}
			req.Components = DefaultStructure(req.MonthlyGross)
		}
		b, _ := json.Marshal(req.Components)
		out, err := queryOneJSON(ctx, tx, `INSERT INTO salary_structures(tenant_id, employee_id, effective_from, components)
			VALUES (app_tenant(), $1, $2, $3) ON CONFLICT (employee_id, effective_from) DO UPDATE SET components=EXCLUDED.components
			RETURNING *`, r.PathValue("id"), req.EffectiveFrom, b)
		if err != nil {
			return nil, badRequest(err.Error())
		}
		audit(ctx, tx, "api", "upsert", "salary_structure", r.PathValue("id"), req)
		return out, nil
	})
}

func (s *Server) listSalaryStructures(w http.ResponseWriter, r *http.Request) {
	s.run(w, r, 200, func(ctx context.Context, tx *sql.Tx) (any, error) {
		return queryJSON(ctx, tx, `SELECT * FROM salary_structures WHERE employee_id=$1 ORDER BY effective_from DESC`, r.PathValue("id"))
	})
}

// ---------------------------------------------------------------------------
// Shifts, rosters, holidays
// ---------------------------------------------------------------------------

type shiftReq struct {
	OutletID           string          `json:"outlet_id"`
	Name               string          `json:"name"`
	Segments           json.RawMessage `json:"segments"`
	GraceMinutes       *int            `json:"grace_minutes"`
	HalfDayMinutes     *int            `json:"half_day_minutes"`
	FullDayMinutes     *int            `json:"full_day_minutes"`
	OTThresholdMinutes *int            `json:"ot_threshold_minutes"`
}

func intOr(p *int, d int) int {
	if p == nil {
		return d
	}
	return *p
}

func (s *Server) createShift(w http.ResponseWriter, r *http.Request) {
	var req shiftReq
	if err := readJSON(r, &req); err != nil {
		s.handleErr(w, err)
		return
	}
	s.run(w, r, 201, func(ctx context.Context, tx *sql.Tx) (any, error) {
		if req.Name == "" || len(req.Segments) == 0 {
			return nil, badRequest("name and segments required")
		}
		return queryOneJSON(ctx, tx, `INSERT INTO shifts(tenant_id,outlet_id,name,segments,grace_minutes,half_day_minutes,full_day_minutes,ot_threshold_minutes)
			VALUES (app_tenant(),$1,$2,$3,$4,$5,$6,$7) RETURNING *`,
			nullStr(req.OutletID), req.Name, []byte(req.Segments), intOr(req.GraceMinutes, 10), intOr(req.HalfDayMinutes, 240),
			intOr(req.FullDayMinutes, 450), intOr(req.OTThresholdMinutes, 30))
	})
}

type rosterEntry struct {
	EmployeeID string `json:"employee_id"`
	WorkDate   string `json:"work_date"`
	ShiftID    string `json:"shift_id"`
	IsWeekOff  bool   `json:"is_week_off"`
}

func (s *Server) putRosters(w http.ResponseWriter, r *http.Request) {
	var req []rosterEntry
	if err := readJSON(r, &req); err != nil {
		s.handleErr(w, err)
		return
	}
	s.run(w, r, 200, func(ctx context.Context, tx *sql.Tx) (any, error) {
		for _, e := range req {
			if _, err := tx.ExecContext(ctx, `INSERT INTO rosters(tenant_id,employee_id,work_date,shift_id,is_week_off)
				VALUES (app_tenant(),$1,$2,$3,$4) ON CONFLICT (employee_id, work_date) DO UPDATE SET shift_id=EXCLUDED.shift_id, is_week_off=EXCLUDED.is_week_off`,
				e.EmployeeID, e.WorkDate, nullStr(e.ShiftID), e.IsWeekOff); err != nil {
				return nil, badRequest(err.Error())
			}
		}
		return map[string]int{"upserted": len(req)}, nil
	})
}

func (s *Server) createHoliday(w http.ResponseWriter, r *http.Request) {
	var req struct {
		OutletID  string `json:"outlet_id"`
		HolidayOn string `json:"holiday_on"`
		Name      string `json:"name"`
	}
	if err := readJSON(r, &req); err != nil {
		s.handleErr(w, err)
		return
	}
	s.run(w, r, 201, func(ctx context.Context, tx *sql.Tx) (any, error) {
		return queryOneJSON(ctx, tx, `INSERT INTO holidays(tenant_id,outlet_id,holiday_on,name) VALUES (app_tenant(),$1,$2,$3) RETURNING *`,
			nullStr(req.OutletID), req.HolidayOn, req.Name)
	})
}
