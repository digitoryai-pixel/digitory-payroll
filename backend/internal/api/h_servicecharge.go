package api

import (
	"context"
	"database/sql"
	"net/http"
	"time"

	"github.com/digitoryai-pixel/digitory-payroll/backend/internal/payroll"
	"github.com/digitoryai-pixel/digitory-payroll/backend/internal/servicecharge"
)

func (s *Server) putGradePoints(w http.ResponseWriter, r *http.Request) {
	var req []struct {
		Grade  string  `json:"grade"`
		Points float64 `json:"points"`
	}
	if err := readJSON(r, &req); err != nil {
		s.handleErr(w, err)
		return
	}
	s.run(w, r, 200, func(ctx context.Context, tx *sql.Tx) (any, error) {
		for _, g := range req {
			if _, err := tx.ExecContext(ctx, `INSERT INTO service_charge_grade_points(tenant_id, grade, points) VALUES (app_tenant(),$1,$2)
				ON CONFLICT (tenant_id, grade) DO UPDATE SET points=EXCLUDED.points`, g.Grade, g.Points); err != nil {
				return nil, badRequest(err.Error())
			}
		}
		return queryJSON(ctx, tx, `SELECT grade, points FROM service_charge_grade_points ORDER BY points DESC`)
	})
}

type poolReq struct {
	OutletID     string `json:"outlet_id"`
	Period       string `json:"period"`        // YYYY-MM
	RetentionBps int64  `json:"retention_bps"` // house share
	Method       string `json:"method"`        // points | equal_per_day
	GrossAmount  *int64 `json:"gross_amount"`  // paise; default = sum of POS daily service charge
}

// distributePool (re)builds an outlet's monthly pool from POS service-charge
// data and allocates it to staff by grade points × days present.
func (s *Server) distributePool(w http.ResponseWriter, r *http.Request) {
	var req poolReq
	if err := readJSON(r, &req); err != nil {
		s.handleErr(w, err)
		return
	}
	s.run(w, r, 200, func(ctx context.Context, tx *sql.Tx) (any, error) {
		period, err := parseMonth(req.Period)
		if err != nil {
			return nil, err
		}
		if req.Method == "" {
			req.Method = "points"
		}
		end := period.AddDate(0, 1, -1)
		var gross int64
		if req.GrossAmount != nil {
			gross = *req.GrossAmount
		} else if err := tx.QueryRowContext(ctx, `SELECT coalesce(sum(amount),0) FROM service_charge_daily WHERE outlet_id=$1 AND business_date BETWEEN $2 AND $3`,
			req.OutletID, period, end).Scan(&gross); err != nil {
			return nil, err
		}
		var poolID, status string
		err = tx.QueryRowContext(ctx, `INSERT INTO service_charge_pools(tenant_id,outlet_id,period,gross_amount,retention_bps,method)
			VALUES (app_tenant(),$1,$2,$3,$4,$5)
			ON CONFLICT (outlet_id, period) DO UPDATE SET gross_amount=EXCLUDED.gross_amount, retention_bps=EXCLUDED.retention_bps, method=EXCLUDED.method
			RETURNING id, status`, req.OutletID, period, gross, req.RetentionBps, req.Method).Scan(&poolID, &status)
		if err != nil {
			return nil, badRequest(err.Error())
		}
		if status == "paid" {
			return nil, conflict("pool already paid out in a locked payroll run")
		}

		points := map[string]float64{}
		pr, err := tx.QueryContext(ctx, `SELECT grade, points FROM service_charge_grade_points`)
		if err != nil {
			return nil, err
		}
		for pr.Next() {
			var g string
			var p float64
			pr.Scan(&g, &p)
			points[g] = p
		}
		pr.Close()

		rows, err := tx.QueryContext(ctx, `
			SELECT e.id, coalesce(e.grade,''), e.doj, e.dol,
			       count(a.*) AS tracked,
			       coalesce(sum(CASE a.status WHEN 'P' THEN 1 WHEN 'HD' THEN 0.5 ELSE 0 END),0)::float8 AS present
			FROM employees e
			LEFT JOIN attendance_days a ON a.employee_id=e.id AND a.work_date BETWEEN $2 AND $3
			WHERE e.outlet_id=$1 AND e.doj <= $3 AND (e.dol IS NULL OR e.dol >= $2)
			GROUP BY e.id`, req.OutletID, period, end)
		if err != nil {
			return nil, err
		}
		var members []servicecharge.Member
		for rows.Next() {
			var m servicecharge.Member
			var doj time.Time
			var dol sql.NullTime
			var tracked int
			if err := rows.Scan(&m.EmployeeID, &m.Grade, &doj, &dol, &tracked, &m.DaysPresent); err != nil {
				rows.Close()
				return nil, err
			}
			if tracked == 0 { // outlet not on attendance yet: use days employed
				m.DaysPresent = float64(daysEmployed(period, doj, dol))
			}
			members = append(members, m)
		}
		rows.Close()

		allocs := servicecharge.Distribute(servicecharge.Pool{
			Gross: gross, RetentionBps: req.RetentionBps, Method: req.Method, GradePoints: points, DefaultPoint: 1,
		}, members)
		if _, err := tx.ExecContext(ctx, `DELETE FROM service_charge_allocations WHERE pool_id=$1`, poolID); err != nil {
			return nil, err
		}
		for _, a := range allocs {
			if _, err := tx.ExecContext(ctx, `INSERT INTO service_charge_allocations(pool_id,tenant_id,employee_id,days_present,points,amount)
				VALUES ($1, app_tenant(), $2, $3, $4, $5)`, poolID, a.EmployeeID, a.DaysPresent, a.Points, a.Amount); err != nil {
				return nil, err
			}
		}
		tx.ExecContext(ctx, `UPDATE service_charge_pools SET status='distributed' WHERE id=$1`, poolID)
		audit(ctx, tx, "api", "distribute", "service_charge_pool", poolID, req)
		return poolJSON(ctx, tx, poolID)
	})
}

func poolJSON(ctx context.Context, tx *sql.Tx, poolID string) (any, error) {
	return queryOneJSON(ctx, tx, `
		SELECT p.*, o.name AS outlet,
		  p.gross_amount - p.gross_amount * p.retention_bps / 10000 AS distributable,
		  (SELECT coalesce(json_agg(x ORDER BY x.amount DESC), '[]') FROM (
		     SELECT a.employee_id, e.code, e.name, e.grade, a.days_present, a.points, a.amount
		     FROM service_charge_allocations a JOIN employees e ON e.id=a.employee_id WHERE a.pool_id=p.id) x) AS allocations
		FROM service_charge_pools p JOIN outlets o ON o.id=p.outlet_id WHERE p.id=$1`, poolID)
}

func (s *Server) listPools(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	s.run(w, r, 200, func(ctx context.Context, tx *sql.Tx) (any, error) {
		return queryJSON(ctx, tx, `
			SELECT p.id, p.outlet_id, o.name AS outlet, p.period, p.gross_amount, p.retention_bps, p.method, p.status,
			  p.gross_amount - p.gross_amount * p.retention_bps / 10000 AS distributable,
			  (SELECT count(*) FROM service_charge_allocations a WHERE a.pool_id=p.id) AS staff,
			  (SELECT coalesce(sum(amount),0) FROM service_charge_daily d WHERE d.outlet_id=p.outlet_id
			     AND d.business_date >= p.period AND d.business_date < p.period + interval '1 month') AS pos_collected
			FROM service_charge_pools p JOIN outlets o ON o.id=p.outlet_id
			WHERE ($1='' OR to_char(p.period,'YYYY-MM')=$1)
			ORDER BY p.period DESC, o.name`, q.Get("period"))
	})
}

func daysEmployed(period, doj time.Time, dol sql.NullTime) int {
	days := payroll.DaysIn(period)
	start, end := period, period.AddDate(0, 0, days-1)
	if doj.After(start) {
		start = doj
	}
	if dol.Valid && dol.Time.Before(end) {
		end = dol.Time
	}
	if end.Before(start) {
		return 0
	}
	return int(end.Sub(start).Hours()/24) + 1
}
