package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"time"
	_ "time/tzdata"

	"github.com/digitoryai-pixel/digitory-payroll/backend/internal/attendance"
)

type tenantSettings struct {
	Timezone     string  `json:"timezone"`
	MinFaceScore float32 `json:"min_face_score"`
}

func loadSettings(ctx context.Context, tx *sql.Tx) (tenantSettings, *time.Location) {
	st := tenantSettings{Timezone: "Asia/Kolkata", MinFaceScore: 0.8}
	var raw []byte
	if err := tx.QueryRowContext(ctx, `SELECT settings FROM tenants WHERE id=app_tenant()`).Scan(&raw); err == nil {
		_ = json.Unmarshal(raw, &st)
	}
	loc, err := time.LoadLocation(st.Timezone)
	if err != nil {
		loc, _ = time.LoadLocation("Asia/Kolkata")
	}
	return st, loc
}

// ---------------------------------------------------------------------------
// Punch ingestion — face terminals, biometric devices, the staff app
// (geo-selfie, with offline queue) and Digitory POS logins all post here.
// ---------------------------------------------------------------------------

type punchReq struct {
	EmployeeID      string   `json:"employee_id"`
	EmployeeCode    string   `json:"employee_code"`
	DigitoryStaffID string   `json:"digitory_staff_id"`
	OutletID        string   `json:"outlet_id"`
	PunchedAt       string   `json:"punched_at"` // RFC3339 with offset
	Source          string   `json:"source"`
	DeviceID        string   `json:"device_id"`
	Lat             *float64 `json:"lat"`
	Lng             *float64 `json:"lng"`
	SelfieURL       string   `json:"selfie_url"`
	FaceMatchScore  *float32 `json:"face_match_score"`
	CapturedOffline bool     `json:"captured_offline"`
	ClientPunchID   string   `json:"client_punch_id"`
}

type punchResult struct {
	Index  int      `json:"index"`
	Status string   `json:"status"` // accepted | duplicate | rejected
	Flags  []string `json:"flags,omitempty"`
	Error  string   `json:"error,omitempty"`
}

func ingestPunch(ctx context.Context, tx *sql.Tx, p punchReq, st tenantSettings) punchResult {
	at, err := time.Parse(time.RFC3339, p.PunchedAt)
	if err != nil {
		return punchResult{Status: "rejected", Error: "punched_at must be RFC3339"}
	}
	var empID string
	var outletID sql.NullString
	err = tx.QueryRowContext(ctx, `SELECT id, outlet_id FROM employees
		WHERE ($1 <> '' AND id::text=$1) OR ($2 <> '' AND code=$2) OR ($3 <> '' AND digitory_staff_id=$3) LIMIT 1`,
		p.EmployeeID, p.EmployeeCode, p.DigitoryStaffID).Scan(&empID, &outletID)
	if err != nil {
		return punchResult{Status: "rejected", Error: "unknown employee"}
	}
	if p.OutletID != "" {
		outletID = sql.NullString{String: p.OutletID, Valid: true}
	}
	var fence *attendance.Geofence
	if outletID.Valid {
		var lat, lng sql.NullFloat64
		var radius int
		if tx.QueryRowContext(ctx, `SELECT geo_lat, geo_lng, geo_radius_m FROM outlets WHERE id=$1`, outletID.String).Scan(&lat, &lng, &radius) == nil && lat.Valid {
			fence = &attendance.Geofence{Lat: lat.Float64, Lng: lng.Float64, RadiusM: float64(radius)}
		}
	}
	flags := attendance.ValidatePunch(p.Source, p.Lat, p.Lng, fence, p.FaceMatchScore, st.MinFaceScore)
	if p.CapturedOffline {
		flags = append(flags, "offline_sync")
	}
	if flags == nil {
		flags = []string{}
	}
	fb, _ := json.Marshal(flags)
	res, err := tx.ExecContext(ctx, `INSERT INTO punches(tenant_id,employee_id,outlet_id,punched_at,source,device_id,lat,lng,selfie_url,face_match_score,captured_offline,client_punch_id,flags)
		VALUES (app_tenant(),$1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11, ARRAY(SELECT jsonb_array_elements_text($12::jsonb)))
		ON CONFLICT (tenant_id, client_punch_id) DO NOTHING`,
		empID, outletID, at, p.Source, nullStr(p.DeviceID), p.Lat, p.Lng, nullStr(p.SelfieURL), p.FaceMatchScore,
		p.CapturedOffline, nullStr(p.ClientPunchID), fb)
	if err != nil {
		return punchResult{Status: "rejected", Error: err.Error()}
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return punchResult{Status: "duplicate"}
	}
	return punchResult{Status: "accepted", Flags: flags}
}

func (s *Server) ingestPunches(w http.ResponseWriter, r *http.Request) {
	var req []punchReq
	if err := readJSON(r, &req); err != nil {
		s.handleErr(w, err)
		return
	}
	s.run(w, r, 200, func(ctx context.Context, tx *sql.Tx) (any, error) {
		st, _ := loadSettings(ctx, tx)
		out := make([]punchResult, 0, len(req))
		for i, p := range req {
			// savepoint so one bad row doesn't abort the batch
			tx.ExecContext(ctx, `SAVEPOINT p`)
			res := ingestPunch(ctx, tx, p, st)
			if res.Status == "rejected" {
				tx.ExecContext(ctx, `ROLLBACK TO SAVEPOINT p`)
			}
			res.Index = i
			out = append(out, res)
		}
		return out, nil
	})
}

// ---------------------------------------------------------------------------
// Daily attendance computation
// ---------------------------------------------------------------------------

type computeReq struct {
	From        string   `json:"from"`
	To          string   `json:"to"`
	EmployeeIDs []string `json:"employee_ids"`
}

func (s *Server) computeAttendance(w http.ResponseWriter, r *http.Request) {
	var req computeReq
	if err := readJSON(r, &req); err != nil {
		s.handleErr(w, err)
		return
	}
	s.run(w, r, 200, func(ctx context.Context, tx *sql.Tx) (any, error) {
		from, err := parseDate(req.From)
		if err != nil {
			return nil, err
		}
		to, err := parseDate(req.To)
		if err != nil {
			return nil, err
		}
		if to.Before(from) || to.Sub(from) > 62*24*time.Hour {
			return nil, badRequest("range must be 0–62 days")
		}
		n, err := ComputeAttendanceRange(ctx, tx, from, to, req.EmployeeIDs)
		return map[string]int{"days_computed": n}, err
	})
}

type shiftRow struct {
	ID    string
	Shift attendance.Shift
}

func loadShift(ctx context.Context, tx *sql.Tx, q string, args ...any) (*shiftRow, error) {
	var sr shiftRow
	var segs []byte
	err := tx.QueryRowContext(ctx, `SELECT id, segments, grace_minutes, half_day_minutes, full_day_minutes, ot_threshold_minutes FROM shifts `+q, args...).
		Scan(&sr.ID, &segs, &sr.Shift.GraceMinutes, &sr.Shift.HalfDayMinutes, &sr.Shift.FullDayMinutes, &sr.Shift.OTThresholdMinutes)
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(segs, &sr.Shift.Segments); err != nil {
		return nil, err
	}
	return &sr, nil
}

// ComputeAttendanceRange (re)computes attendance_days for employees over a
// date range. Manager overrides (leave, regularisation) are preserved.
func ComputeAttendanceRange(ctx context.Context, tx *sql.Tx, from, to time.Time, employeeIDs []string) (int, error) {
	_, loc := loadSettings(ctx, tx)
	rows, err := tx.QueryContext(ctx, `SELECT id, outlet_id, doj, dol FROM employees
		WHERE status <> 'exited' OR dol >= $1`, from)
	if err != nil {
		return 0, err
	}
	type emp struct {
		id     string
		outlet sql.NullString
		doj    time.Time
		dol    sql.NullTime
	}
	var emps []emp
	for rows.Next() {
		var e emp
		if err := rows.Scan(&e.id, &e.outlet, &e.doj, &e.dol); err != nil {
			rows.Close()
			return 0, err
		}
		if len(employeeIDs) > 0 && !contains(employeeIDs, e.id) {
			continue
		}
		emps = append(emps, e)
	}
	rows.Close()

	count := 0
	for _, e := range emps {
		// Default shift: outlet shift, else tenant-wide shift.
		def, _ := loadShift(ctx, tx, `WHERE outlet_id IS NOT DISTINCT FROM $1 OR outlet_id IS NULL ORDER BY outlet_id NULLS LAST, created_at LIMIT 1`, e.outlet)
		for d := from; !d.After(to); d = d.AddDate(0, 0, 1) {
			if d.Before(e.doj) || (e.dol.Valid && d.After(e.dol.Time)) {
				continue
			}
			var overridden bool
			_ = tx.QueryRowContext(ctx, `SELECT overridden_by IS NOT NULL FROM attendance_days WHERE employee_id=$1 AND work_date=$2`, e.id, d).Scan(&overridden)
			if overridden {
				continue
			}
			sh := def
			weekOff := false
			var rShift sql.NullString
			if tx.QueryRowContext(ctx, `SELECT shift_id, is_week_off FROM rosters WHERE employee_id=$1 AND work_date=$2`, e.id, d).Scan(&rShift, &weekOff) == nil && rShift.Valid {
				if rs, err := loadShift(ctx, tx, `WHERE id=$1`, rShift.String); err == nil {
					sh = rs
				}
			}
			if sh == nil {
				continue // no shift configured — nothing to evaluate against
			}
			var holiday bool
			_ = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM holidays WHERE holiday_on=$1 AND (outlet_id IS NULL OR outlet_id IS NOT DISTINCT FROM $2))`, d, e.outlet).Scan(&holiday)

			capFrom, capTo, err := sh.Shift.CaptureRange(d, loc)
			if err != nil {
				return count, badRequest(err.Error())
			}
			// Capture range = 4h before first segment to 6h after last. Restaurant
			// shifts leave a >10h gap between days, so ranges don't overlap.
			prs, err := tx.QueryContext(ctx, `SELECT punched_at, flags::text FROM punches WHERE employee_id=$1 AND punched_at >= $2 AND punched_at < $3 ORDER BY punched_at`,
				e.id, capFrom, capTo)
			if err != nil {
				return count, err
			}
			var punches []attendance.Punch
			for prs.Next() {
				var p attendance.Punch
				var flags string
				if err := prs.Scan(&p.At, &flags); err == nil {
					p.At = p.At.In(loc)
					if flags != "{}" {
						p.Flags = []string{"punch_flagged"}
					}
					punches = append(punches, p)
				}
			}
			prs.Close()
			day := attendance.Compute(sh.Shift, d, loc, punches, weekOff, holiday)
			fb, _ := json.Marshal(day.Flags)
			if _, err := tx.ExecContext(ctx, `INSERT INTO attendance_days(tenant_id,employee_id,work_date,shift_id,status,first_in,last_out,worked_minutes,late_minutes,ot_minutes,flags,computed_at)
				VALUES (app_tenant(),$1,$2,$3,$4,$5,$6,$7,$8,$9, ARRAY(SELECT jsonb_array_elements_text($10::jsonb)), now())
				ON CONFLICT (employee_id, work_date) DO UPDATE SET shift_id=EXCLUDED.shift_id, status=EXCLUDED.status,
				  first_in=EXCLUDED.first_in, last_out=EXCLUDED.last_out, worked_minutes=EXCLUDED.worked_minutes,
				  late_minutes=EXCLUDED.late_minutes, ot_minutes=EXCLUDED.ot_minutes, flags=EXCLUDED.flags, computed_at=now()`,
				e.id, d, sh.ID, day.Status, day.FirstIn, day.LastOut, day.WorkedMinutes, day.LateMinutes, day.OTMinutes, fb); err != nil {
				return count, err
			}
			count++
		}
	}
	return count, nil
}

func contains(s []string, x string) bool {
	for _, v := range s {
		if v == x {
			return true
		}
	}
	return false
}

func (s *Server) listAttendance(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	s.run(w, r, 200, func(ctx context.Context, tx *sql.Tx) (any, error) {
		from, err := parseDate(q.Get("from"))
		if err != nil {
			return nil, err
		}
		to, err := parseDate(q.Get("to"))
		if err != nil {
			return nil, err
		}
		return queryJSON(ctx, tx, `
			SELECT a.employee_id, e.code, e.name, o.name AS outlet, a.work_date, a.status, a.first_in, a.last_out,
			       a.worked_minutes, a.late_minutes, a.ot_minutes, a.flags, a.overridden_by
			FROM attendance_days a JOIN employees e ON e.id=a.employee_id LEFT JOIN outlets o ON o.id=e.outlet_id
			WHERE a.work_date BETWEEN $1 AND $2 AND ($3='' OR a.employee_id::text=$3) AND ($4='' OR e.outlet_id::text=$4)
			ORDER BY e.code, a.work_date`, from, to, q.Get("employee_id"), q.Get("outlet_id"))
	})
}

func (s *Server) overrideAttendance(w http.ResponseWriter, r *http.Request) {
	var req struct {
		EmployeeID string `json:"employee_id"`
		WorkDate   string `json:"work_date"`
		Status     string `json:"status"`
		By         string `json:"by"`
		Reason     string `json:"reason"`
	}
	if err := readJSON(r, &req); err != nil {
		s.handleErr(w, err)
		return
	}
	s.run(w, r, 200, func(ctx context.Context, tx *sql.Tx) (any, error) {
		if req.By == "" {
			return nil, badRequest("by (manager name) required")
		}
		out, err := queryOneJSON(ctx, tx, `INSERT INTO attendance_days(tenant_id,employee_id,work_date,status,overridden_by)
			VALUES (app_tenant(),$1,$2,$3,$4)
			ON CONFLICT (employee_id, work_date) DO UPDATE SET status=EXCLUDED.status, overridden_by=EXCLUDED.overridden_by
			RETURNING *`, req.EmployeeID, req.WorkDate, req.Status, req.By)
		if err != nil {
			return nil, badRequest(err.Error())
		}
		audit(ctx, tx, req.By, "override", "attendance", req.EmployeeID+"/"+req.WorkDate, req)
		return out, nil
	})
}
