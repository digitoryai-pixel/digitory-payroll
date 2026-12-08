// Package api exposes the payroll service over HTTP (Go 1.22+ ServeMux).
//
// Auth:
//   - Platform routes (/v1/platform/*): X-Platform-Key — used by Digitory
//     backoffice to provision a tenant when a customer turns payroll on.
//   - Tenant routes: Authorization: Bearer dp_live_... (one key per tenant).
//   - Digitory webhooks: X-Digitory-Account + X-Digitory-Signature (HMAC).
package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/digitoryai-pixel/digitory-payroll/backend/internal/auth"
	"github.com/digitoryai-pixel/digitory-payroll/backend/internal/db"
	"github.com/digitoryai-pixel/digitory-payroll/backend/internal/face"
)

type Server struct {
	DB          *db.DB
	PlatformKey string
	CORSOrigin  string
	Log         *slog.Logger
	Face        *face.Client // nil = face recognition disabled
}

type ctxKey int

const tenantKey ctxKey = 1

func tenantID(r *http.Request) string { return r.Context().Value(tenantKey).(string) }

func (s *Server) Routes() http.Handler {
	m := http.NewServeMux()
	m.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("ok")) })

	// Platform
	m.HandleFunc("POST /v1/platform/tenants", s.platform(s.createTenant))

	// Digitory → payroll webhooks
	m.HandleFunc("POST /v1/integrations/digitory/webhooks", s.digitoryWebhook)

	t := func(pattern string, h http.HandlerFunc) { m.HandleFunc(pattern, s.tenant(h)) }
	t("GET /v1/me", s.me)
	t("GET /v1/dashboard", s.dashboard)

	t("GET /v1/legal-entities", s.list(`SELECT * FROM legal_entities ORDER BY name`))
	t("POST /v1/legal-entities", s.createLegalEntity)
	t("GET /v1/outlets", s.list(`SELECT * FROM outlets ORDER BY name`))
	t("POST /v1/outlets", s.createOutlet)

	t("GET /v1/employees", s.listEmployees)
	t("POST /v1/employees", s.createEmployee)
	t("GET /v1/employees/{id}", s.getEmployee)
	t("PATCH /v1/employees/{id}", s.patchEmployee)
	t("GET /v1/employees/{id}/salary-structures", s.listSalaryStructures)
	t("POST /v1/employees/{id}/salary-structures", s.createSalaryStructure)

	t("GET /v1/shifts", s.list(`SELECT * FROM shifts ORDER BY name`))
	t("POST /v1/shifts", s.createShift)
	t("PUT /v1/rosters", s.putRosters)
	t("POST /v1/holidays", s.createHoliday)

	t("POST /v1/punches", s.ingestPunches)
	t("POST /v1/attendance/compute", s.computeAttendance)
	t("GET /v1/attendance", s.listAttendance)
	t("PUT /v1/attendance/override", s.overrideAttendance)

	t("GET /v1/service-charge/grade-points", s.list(`SELECT grade, points FROM service_charge_grade_points ORDER BY points DESC`))
	t("PUT /v1/service-charge/grade-points", s.putGradePoints)
	t("POST /v1/service-charge/pools", s.distributePool)
	t("GET /v1/service-charge/pools", s.listPools)

	t("POST /v1/payroll/adjustments", s.createAdjustment)
	t("GET /v1/payroll-runs", s.listRuns)
	t("POST /v1/payroll-runs", s.createRun)
	t("GET /v1/payroll-runs/{id}", s.getRun)
	t("POST /v1/payroll-runs/{id}/compute", s.computeRun)
	t("POST /v1/payroll-runs/{id}/lock", s.lockRun)
	t("GET /v1/payroll-runs/{id}/exports/{kind}", s.exportRun)
	t("GET /v1/payslips/{id}", s.getPayslip)
	t("GET /v1/payslips/{id}/html", s.payslipHTML)

	// Face recognition (in-house)
	t("GET /v1/employees/{id}/face", s.getFaceStatus)
	t("POST /v1/employees/{id}/face/consent", s.faceConsent)
	t("POST /v1/employees/{id}/face/enroll", s.enrollFace)
	t("DELETE /v1/employees/{id}/face", s.deleteFace)
	t("GET /v1/kiosk-devices", s.list(`SELECT d.id, d.name, d.prefix, d.outlet_id, o.name AS outlet, d.created_at, d.last_seen_at, d.revoked_at
		FROM kiosk_devices d JOIN outlets o ON o.id=d.outlet_id ORDER BY o.name, d.name`))
	t("POST /v1/kiosk-devices", s.createKiosk)
	t("POST /v1/kiosk-devices/{id}/revoke", s.revokeKiosk)
	t("GET /v1/face/attempts", s.listFaceAttempts)
	m.HandleFunc("GET /v1/kiosk/hello", s.kiosk(s.kioskHello))
	m.HandleFunc("POST /v1/kiosk/challenge", s.kiosk(s.kioskChallenge))
	m.HandleFunc("POST /v1/kiosk/punch", s.kiosk(s.kioskPunch))

	return s.cors(s.logging(m))
}

// ---------------------------------------------------------------------------
// Middleware
// ---------------------------------------------------------------------------

func (s *Server) logging(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		next.ServeHTTP(w, r)
		s.Log.Info("http", "method", r.Method, "path", r.URL.Path, "ms", time.Since(start).Milliseconds())
	})
}

func (s *Server) cors(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.CORSOrigin != "" {
			w.Header().Set("Access-Control-Allow-Origin", s.CORSOrigin)
			w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type, X-Kiosk-Token")
			w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE")
			if r.Method == http.MethodOptions {
				w.WriteHeader(http.StatusNoContent)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) platform(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.PlatformKey == "" || !auth.ConstantEq(r.Header.Get("X-Platform-Key"), s.PlatformKey) {
			fail(w, http.StatusUnauthorized, "invalid platform key")
			return
		}
		h(w, r)
	}
}

func (s *Server) tenant(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		key := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		if key == "" {
			fail(w, http.StatusUnauthorized, "missing API key")
			return
		}
		var tid string
		err := s.DB.Platform(r.Context(), func(tx *sql.Tx) error {
			return tx.QueryRowContext(r.Context(),
				`SELECT tenant_id FROM api_keys WHERE key_hash=$1 AND revoked_at IS NULL`, auth.HashKey(key)).Scan(&tid)
		})
		if err != nil {
			fail(w, http.StatusUnauthorized, "invalid API key")
			return
		}
		h(w, r.WithContext(context.WithValue(r.Context(), tenantKey, tid)))
	}
}

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------

type httpError struct {
	code int
	msg  string
}

func (e httpError) Error() string { return e.msg }

func badRequest(msg string) error { return httpError{http.StatusBadRequest, msg} }
func notFound(msg string) error   { return httpError{http.StatusNotFound, msg} }
func conflict(msg string) error   { return httpError{http.StatusConflict, msg} }

func fail(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}

func (s *Server) handleErr(w http.ResponseWriter, err error) {
	var he httpError
	switch {
	case errors.As(err, &he):
		fail(w, he.code, he.msg)
	case errors.Is(err, sql.ErrNoRows):
		fail(w, http.StatusNotFound, "not found")
	default:
		s.Log.Error("request failed", "err", err)
		fail(w, http.StatusInternalServerError, "internal error")
	}
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	if raw, ok := v.(json.RawMessage); ok {
		w.Write(raw)
		return
	}
	_ = json.NewEncoder(w).Encode(v)
}

func readJSON(r *http.Request, v any) error {
	dec := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 5<<20))
	if err := dec.Decode(v); err != nil {
		return badRequest("invalid JSON: " + err.Error())
	}
	return nil
}

// queryJSON runs a query wrapped in json_agg and returns the raw array.
func queryJSON(ctx context.Context, tx *sql.Tx, q string, args ...any) (json.RawMessage, error) {
	var out []byte
	err := tx.QueryRowContext(ctx, `SELECT coalesce(json_agg(t), '[]'::json) FROM (`+q+`) t`, args...).Scan(&out)
	return out, err
}

func queryOneJSON(ctx context.Context, tx *sql.Tx, q string, args ...any) (json.RawMessage, error) {
	var out []byte
	err := tx.QueryRowContext(ctx, `SELECT row_to_json(t) FROM (`+q+`) t`, args...).Scan(&out)
	return out, err
}

// list returns a handler that runs a fixed tenant-scoped query.
func (s *Server) list(q string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var out json.RawMessage
		err := s.DB.Tenant(r.Context(), tenantID(r), func(tx *sql.Tx) (e error) {
			out, e = queryJSON(r.Context(), tx, q)
			return
		})
		if err != nil {
			s.handleErr(w, err)
			return
		}
		writeJSON(w, 200, out)
	}
}

// run is the common shape: tenant transaction, JSON result.
func (s *Server) run(w http.ResponseWriter, r *http.Request, code int, fn func(ctx context.Context, tx *sql.Tx) (any, error)) {
	var out any
	err := s.DB.Tenant(r.Context(), tenantID(r), func(tx *sql.Tx) (e error) {
		out, e = fn(r.Context(), tx)
		return
	})
	if err != nil {
		s.handleErr(w, err)
		return
	}
	writeJSON(w, code, out)
}

func audit(ctx context.Context, tx *sql.Tx, actor, action, entity, id string, detail any) {
	b, _ := json.Marshal(detail)
	_, _ = tx.ExecContext(ctx, `INSERT INTO audit_log(tenant_id, actor, action, entity, entity_id, detail)
		VALUES (app_tenant(), $1, $2, $3, $4, $5)`, actor, action, entity, id, b)
}

func parseMonth(s string) (time.Time, error) {
	t, err := time.Parse("2006-01", s)
	if err != nil {
		t, err = time.Parse("2006-01-02", s)
		if err != nil {
			return time.Time{}, badRequest("period must be YYYY-MM")
		}
	}
	return time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, time.UTC), nil
}

func parseDate(s string) (time.Time, error) {
	t, err := time.Parse("2006-01-02", s)
	if err != nil {
		return time.Time{}, badRequest("date must be YYYY-MM-DD: " + s)
	}
	return t, nil
}

func nullStr(s string) any {
	if s == "" {
		return nil
	}
	return s
}
