package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"net/http"

	"github.com/digitoryai-pixel/digitory-payroll/backend/internal/auth"
)

// Digitory → Payroll webhook envelope.
//
//	POST /v1/integrations/digitory/webhooks
//	X-Digitory-Account:   <digitory account id>
//	X-Digitory-Signature: sha256=<hex HMAC of raw body with the tenant webhook secret>
//	{"id":"evt_…","type":"staff.upserted","occurred_at":"…","data":{…}}
type webhookEvent struct {
	ID         string          `json:"id"`
	Type       string          `json:"type"`
	OccurredAt string          `json:"occurred_at"`
	Data       json.RawMessage `json:"data"`
}

func (s *Server) digitoryWebhook(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 2<<20))
	if err != nil {
		fail(w, 400, "body too large")
		return
	}
	account := r.Header.Get("X-Digitory-Account")
	var tid, secret string
	err = s.DB.Platform(r.Context(), func(tx *sql.Tx) error {
		return tx.QueryRowContext(r.Context(), `SELECT id, webhook_secret FROM tenants WHERE digitory_account_id=$1`, account).Scan(&tid, &secret)
	})
	if err != nil || !auth.VerifySignature(secret, body, r.Header.Get("X-Digitory-Signature")) {
		fail(w, 401, "invalid account or signature")
		return
	}
	var ev webhookEvent
	if err := json.Unmarshal(body, &ev); err != nil || ev.ID == "" || ev.Type == "" {
		fail(w, 400, "invalid event")
		return
	}
	var status string
	err = s.DB.Tenant(r.Context(), tid, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(r.Context(), `INSERT INTO webhook_events(tenant_id,event_id,type,payload) VALUES (app_tenant(),$1,$2,$3)
			ON CONFLICT DO NOTHING`, ev.ID, ev.Type, body)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			status = "duplicate"
			return nil
		}
		status = "processed"
		return handleDigitoryEvent(r.Context(), tx, ev)
	})
	if err != nil {
		s.handleErr(w, err)
		return
	}
	writeJSON(w, 200, map[string]string{"status": status, "id": ev.ID})
}

func outletByDigitoryID(ctx context.Context, tx *sql.Tx, id string) (string, sql.NullString, error) {
	var oid string
	var le sql.NullString
	err := tx.QueryRowContext(ctx, `SELECT id, legal_entity_id FROM outlets WHERE digitory_outlet_id=$1`, id).Scan(&oid, &le)
	if err == sql.ErrNoRows {
		return "", le, badRequest("unknown Digitory outlet " + id + " — send outlet.upserted first")
	}
	return oid, le, err
}

func handleDigitoryEvent(ctx context.Context, tx *sql.Tx, ev webhookEvent) error {
	switch ev.Type {
	case "outlet.upserted":
		var d struct {
			OutletID      string   `json:"outlet_id"`
			Name          string   `json:"name"`
			City          string   `json:"city"`
			StateCode     string   `json:"state_code"`
			Lat           *float64 `json:"lat"`
			Lng           *float64 `json:"lng"`
			LegalEntityID string   `json:"legal_entity_id"` // payroll legal entity id, optional
		}
		if err := json.Unmarshal(ev.Data, &d); err != nil {
			return badRequest(err.Error())
		}
		if d.LegalEntityID == "" { // default: tenant's first legal entity
			tx.QueryRowContext(ctx, `SELECT id FROM legal_entities ORDER BY created_at LIMIT 1`).Scan(&d.LegalEntityID)
		}
		_, err := upsertOutlet(ctx, tx, outletReq{Name: d.Name, City: d.City, StateCode: d.StateCode, DigitoryOutletID: d.OutletID,
			GeoLat: d.Lat, GeoLng: d.Lng, LegalEntityID: d.LegalEntityID})
		return err

	case "staff.upserted":
		var d struct {
			StaffID      string `json:"staff_id"`
			OutletID     string `json:"outlet_id"`
			EmployeeCode string `json:"employee_code"`
			Name         string `json:"name"`
			Designation  string `json:"designation"`
			Department   string `json:"department"`
			Grade        string `json:"grade"`
			Mobile       string `json:"mobile"`
			Email        string `json:"email"`
			Gender       string `json:"gender"`
			DOJ          string `json:"doj"`
			MonthlyGross int64  `json:"monthly_gross"` // paise, optional
		}
		if err := json.Unmarshal(ev.Data, &d); err != nil {
			return badRequest(err.Error())
		}
		oid, le, err := outletByDigitoryID(ctx, tx, d.OutletID)
		if err != nil {
			return err
		}
		code := d.EmployeeCode
		if code == "" {
			code = "DG-" + d.StaffID
		}
		if err := upsertStaff(ctx, tx, employeeReq{DigitoryStaffID: d.StaffID, OutletID: oid, LegalEntityID: le.String, Code: code,
			Name: d.Name, Designation: d.Designation, Department: d.Department, Grade: d.Grade, Mobile: d.Mobile,
			Email: d.Email, Gender: d.Gender, DOJ: d.DOJ}); err != nil {
			return badRequest(err.Error())
		}
		if d.MonthlyGross > 0 {
			comps, _ := json.Marshal(DefaultStructure(d.MonthlyGross))
			_, err = tx.ExecContext(ctx, `INSERT INTO salary_structures(tenant_id, employee_id, effective_from, components)
				SELECT app_tenant(), id, doj, $2 FROM employees WHERE digitory_staff_id=$1
				AND NOT EXISTS (SELECT 1 FROM salary_structures s WHERE s.employee_id=employees.id)`, d.StaffID, comps)
		}
		return err

	case "staff.exited":
		var d struct {
			StaffID string `json:"staff_id"`
			DOL     string `json:"dol"`
		}
		if err := json.Unmarshal(ev.Data, &d); err != nil {
			return badRequest(err.Error())
		}
		var empID string
		if err := tx.QueryRowContext(ctx, `UPDATE employees SET status='exited', dol=$2, updated_at=now() WHERE digitory_staff_id=$1 RETURNING id`,
			d.StaffID, d.DOL).Scan(&empID); err != nil {
			return badRequest("unknown staff " + d.StaffID)
		}
		// Purpose over: erase face templates (DPDP Act data minimisation).
		return eraseFace(ctx, tx, empID)

	case "pos.service_charge.daily":
		var d struct {
			OutletID     string `json:"outlet_id"`
			BusinessDate string `json:"business_date"`
			Amount       int64  `json:"amount"` // paise
		}
		if err := json.Unmarshal(ev.Data, &d); err != nil {
			return badRequest(err.Error())
		}
		oid, _, err := outletByDigitoryID(ctx, tx, d.OutletID)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO service_charge_daily(tenant_id,outlet_id,business_date,amount)
			VALUES (app_tenant(),$1,$2,$3) ON CONFLICT (outlet_id, business_date) DO UPDATE SET amount=EXCLUDED.amount`, oid, d.BusinessDate, d.Amount)
		return err

	case "pos.staff_clock":
		var d struct {
			StaffID  string `json:"staff_id"`
			OutletID string `json:"outlet_id"`
			At       string `json:"at"`
		}
		if err := json.Unmarshal(ev.Data, &d); err != nil {
			return badRequest(err.Error())
		}
		var oid string
		if d.OutletID != "" {
			oid, _, _ = outletByDigitoryID(ctx, tx, d.OutletID)
		}
		st, _ := loadSettings(ctx, tx)
		res := ingestPunch(ctx, tx, punchReq{DigitoryStaffID: d.StaffID, OutletID: oid, PunchedAt: d.At, Source: "pos",
			ClientPunchID: "pos:" + ev.ID}, st)
		if res.Status == "rejected" {
			return badRequest(res.Error)
		}
		return nil
	}
	return badRequest("unsupported event type " + ev.Type)
}
