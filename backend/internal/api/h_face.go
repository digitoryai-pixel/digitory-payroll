package api

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/digitoryai-pixel/digitory-payroll/backend/internal/auth"
	"github.com/digitoryai-pixel/digitory-payroll/backend/internal/face"
)

// ---------------------------------------------------------------------------
// Consent (Digital Personal Data Protection Act 2023): face data is collected
// only after a recorded consent, only embeddings are kept, and withdrawing
// consent or exiting the company deletes them.
// ---------------------------------------------------------------------------

const FaceNoticeVersion = "face-attendance-notice-v1"

func (s *Server) faceConsent(w http.ResponseWriter, r *http.Request) {
	var req struct {
		RecordedBy string `json:"recorded_by"`
		Version    string `json:"notice_version"`
	}
	if err := readJSON(r, &req); err != nil {
		s.handleErr(w, err)
		return
	}
	s.run(w, r, 200, func(ctx context.Context, tx *sql.Tx) (any, error) {
		if req.RecordedBy == "" {
			return nil, badRequest("recorded_by required")
		}
		if req.Version == "" {
			req.Version = FaceNoticeVersion
		}
		res, err := tx.ExecContext(ctx, `UPDATE employees SET face_consent_at=now(), face_consent_by=$2, face_consent_version=$3,
			face_withdrawn_at=NULL, updated_at=now() WHERE id=$1`, r.PathValue("id"), req.RecordedBy, req.Version)
		if err != nil {
			return nil, err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return nil, notFound("employee not found")
		}
		audit(ctx, tx, req.RecordedBy, "consent", "face", r.PathValue("id"), req)
		return faceStatus(ctx, tx, r.PathValue("id"))
	})
}

func faceStatus(ctx context.Context, tx *sql.Tx, empID string) (json.RawMessage, error) {
	return queryOneJSON(ctx, tx, `SELECT e.id AS employee_id, e.face_consent_at, e.face_consent_by, e.face_consent_version, e.face_withdrawn_at,
		(SELECT count(*) FROM face_templates t WHERE t.employee_id=e.id) AS templates,
		(SELECT max(created_at) FROM face_templates t WHERE t.employee_id=e.id) AS enrolled_at,
		(SELECT max(model) FROM face_templates t WHERE t.employee_id=e.id) AS model
		FROM employees e WHERE e.id=$1`, empID)
}

func (s *Server) getFaceStatus(w http.ResponseWriter, r *http.Request) {
	s.run(w, r, 200, func(ctx context.Context, tx *sql.Tx) (any, error) { return faceStatus(ctx, tx, r.PathValue("id")) })
}

// DELETE: withdraw consent and erase templates.
func (s *Server) deleteFace(w http.ResponseWriter, r *http.Request) {
	s.run(w, r, 200, func(ctx context.Context, tx *sql.Tx) (any, error) {
		if err := eraseFace(ctx, tx, r.PathValue("id")); err != nil {
			return nil, err
		}
		audit(ctx, tx, "api", "erase", "face", r.PathValue("id"), nil)
		return faceStatus(ctx, tx, r.PathValue("id"))
	})
}

func eraseFace(ctx context.Context, tx *sql.Tx, empID string) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM face_templates WHERE employee_id=$1`, empID); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `UPDATE employees SET face_withdrawn_at=now(), face_template_ref=NULL WHERE id=$1 AND face_consent_at IS NOT NULL`, empID)
	return err
}

// ---------------------------------------------------------------------------
// Enrolment
// ---------------------------------------------------------------------------

type imagesReq struct {
	Images []string `json:"images"`
}

func readImages(r *http.Request) (imagesReq, error) {
	var req imagesReq
	dec := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 16<<20))
	if err := dec.Decode(&req); err != nil {
		return req, badRequest("invalid JSON: " + err.Error())
	}
	if len(req.Images) == 0 || len(req.Images) > 8 {
		return req, badRequest("send 1–8 images (base64 JPEG)")
	}
	return req, nil
}

func loadCandidates(ctx context.Context, tx *sql.Tx, where string, args ...any) ([]face.Candidate, error) {
	rows, err := tx.QueryContext(ctx, `SELECT t.employee_id, t.embedding FROM face_templates t JOIN employees e ON e.id=t.employee_id
		WHERE e.status <> 'exited' AND e.face_withdrawn_at IS NULL `+where+` ORDER BY t.employee_id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []face.Candidate
	for rows.Next() {
		var id string
		var b []byte
		if err := rows.Scan(&id, &b); err != nil {
			return nil, err
		}
		e, err := face.Decode(b)
		if err != nil {
			continue
		}
		if len(out) == 0 || out[len(out)-1].EmployeeID != id {
			out = append(out, face.Candidate{EmployeeID: id})
		}
		out[len(out)-1].Templates = append(out[len(out)-1].Templates, e)
	}
	return out, rows.Err()
}

func (s *Server) enrollFace(w http.ResponseWriter, r *http.Request) {
	req, err := readImages(r)
	if err != nil {
		s.handleErr(w, err)
		return
	}
	empID := r.PathValue("id")
	// Check consent before sending any image to the face service.
	var consented bool
	err = s.DB.Tenant(r.Context(), tenantID(r), func(tx *sql.Tx) error {
		return tx.QueryRowContext(r.Context(), `SELECT face_consent_at IS NOT NULL AND face_withdrawn_at IS NULL FROM employees WHERE id=$1`, empID).Scan(&consented)
	})
	if err != nil {
		s.handleErr(w, err)
		return
	}
	if !consented {
		fail(w, http.StatusPreconditionFailed, "record the employee's consent first (POST /v1/employees/{id}/face/consent)")
		return
	}
	model, frames, err := s.Face.Analyze(r.Context(), "enroll", req.Images)
	if err != nil {
		fail(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	s.run(w, r, 200, func(ctx context.Context, tx *sql.Tx) (any, error) {
		others, err := loadCandidates(ctx, tx, `AND t.employee_id <> $1`, empID)
		if err != nil {
			return nil, err
		}
		res := face.CheckEnrolment(frames, others, face.DefaultEnrol)
		perFrame := make([]map[string]any, len(frames))
		for i, f := range frames {
			perFrame[i] = map[string]any{"ok": f.OK, "error": f.Error, "issues": f.Issues, "quality": f.Quality}
		}
		out := map[string]any{"enrolled": res.OK, "reason": res.Reason, "good_frames": res.Good, "frames": perFrame}
		if res.DuplicateOf != "" {
			var code, name string
			tx.QueryRowContext(ctx, `SELECT code, name FROM employees WHERE id=$1`, res.DuplicateOf).Scan(&code, &name)
			out["duplicate_of"] = map[string]string{"id": res.DuplicateOf, "code": code, "name": name}
			audit(ctx, tx, "api", "duplicate_face", "face", empID, out["duplicate_of"])
		}
		if !res.OK {
			return out, nil
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM face_templates WHERE employee_id=$1`, empID); err != nil {
			return nil, err
		}
		var quals []*face.Quality
		for _, f := range frames {
			if f.OK && len(f.Embedding) == face.Dim {
				quals = append(quals, f.Quality)
			}
		}
		for i, t := range res.Templates {
			q, _ := json.Marshal(quals[i])
			if _, err := tx.ExecContext(ctx, `INSERT INTO face_templates(tenant_id, employee_id, model, embedding, quality) VALUES (app_tenant(),$1,$2,$3,$4)`,
				empID, model, face.Encode(t), q); err != nil {
				return nil, err
			}
		}
		tx.ExecContext(ctx, `UPDATE employees SET face_template_ref=$2, updated_at=now() WHERE id=$1`, empID, "inhouse:"+model)
		audit(ctx, tx, "api", "enroll", "face", empID, map[string]int{"templates": len(res.Templates)})
		out["status"], _ = faceStatus(ctx, tx, empID)
		return out, nil
	})
}

// ---------------------------------------------------------------------------
// Kiosk devices (one per outlet tablet)
// ---------------------------------------------------------------------------

func (s *Server) createKiosk(w http.ResponseWriter, r *http.Request) {
	var req struct {
		OutletID string `json:"outlet_id"`
		Name     string `json:"name"`
	}
	if err := readJSON(r, &req); err != nil {
		s.handleErr(w, err)
		return
	}
	b := make([]byte, 24)
	rand.Read(b)
	token := "dk_" + hex.EncodeToString(b)
	s.run(w, r, 201, func(ctx context.Context, tx *sql.Tx) (any, error) {
		if req.OutletID == "" || req.Name == "" {
			return nil, badRequest("outlet_id and name required")
		}
		var id string
		if err := tx.QueryRowContext(ctx, `INSERT INTO kiosk_devices(tenant_id,outlet_id,name,token_hash,prefix) VALUES (app_tenant(),$1,$2,$3,$4) RETURNING id`,
			req.OutletID, req.Name, auth.HashKey(token), token[:10]).Scan(&id); err != nil {
			return nil, badRequest(err.Error())
		}
		audit(ctx, tx, "api", "create", "kiosk_device", id, req)
		return map[string]string{"id": id, "device_token": token, "note": "Enter this token on the kiosk once; it is not shown again."}, nil
	})
}

func (s *Server) revokeKiosk(w http.ResponseWriter, r *http.Request) {
	s.run(w, r, 200, func(ctx context.Context, tx *sql.Tx) (any, error) {
		_, err := tx.ExecContext(ctx, `UPDATE kiosk_devices SET revoked_at=now() WHERE id=$1`, r.PathValue("id"))
		return map[string]bool{"revoked": err == nil}, err
	})
}

type kioskCtx struct{ TenantID, DeviceID, OutletID, OutletName string }

const kioskKey ctxKey = 2

func (s *Server) kiosk(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		tok := r.Header.Get("X-Kiosk-Token")
		var k kioskCtx
		err := s.DB.Platform(r.Context(), func(tx *sql.Tx) error {
			err := tx.QueryRowContext(r.Context(), `SELECT d.tenant_id, d.id, d.outlet_id, o.name FROM kiosk_devices d JOIN outlets o ON o.id=d.outlet_id
				WHERE d.token_hash=$1 AND d.revoked_at IS NULL`, auth.HashKey(tok)).Scan(&k.TenantID, &k.DeviceID, &k.OutletID, &k.OutletName)
			if err == nil {
				tx.ExecContext(r.Context(), `UPDATE kiosk_devices SET last_seen_at=now() WHERE id=$1`, k.DeviceID)
			}
			return err
		})
		if tok == "" || err != nil {
			fail(w, http.StatusUnauthorized, "invalid kiosk token")
			return
		}
		ctx := context.WithValue(r.Context(), tenantKey, k.TenantID)
		h(w, r.WithContext(context.WithValue(ctx, kioskKey, k)))
	}
}

func kioskOf(r *http.Request) kioskCtx { return r.Context().Value(kioskKey).(kioskCtx) }

func (s *Server) kioskHello(w http.ResponseWriter, r *http.Request) {
	k := kioskOf(r)
	s.run(w, r, 200, func(ctx context.Context, tx *sql.Tx) (any, error) {
		var tenant string
		tx.QueryRowContext(ctx, `SELECT name FROM tenants WHERE id=app_tenant()`).Scan(&tenant)
		return map[string]string{"outlet": k.OutletName, "tenant": tenant, "face_enabled": map[bool]string{true: "yes", false: "no"}[s.Face != nil]}, nil
	})
}

func (s *Server) kioskChallenge(w http.ResponseWriter, r *http.Request) {
	k := kioskOf(r)
	b := make([]byte, 16)
	rand.Read(b)
	nonce := hex.EncodeToString(b)
	ch := face.NewChallenge()
	exp := time.Now().Add(90 * time.Second)
	s.run(w, r, 200, func(ctx context.Context, tx *sql.Tx) (any, error) {
		tx.ExecContext(ctx, `DELETE FROM face_challenges WHERE device_id=$1 AND expires_at < now() - interval '1 hour'`, k.DeviceID)
		_, err := tx.ExecContext(ctx, `INSERT INTO face_challenges(nonce, tenant_id, device_id, challenge, expires_at) VALUES ($1, app_tenant(), $2, $3, $4)`,
			nonce, k.DeviceID, ch, exp)
		return map[string]any{"nonce": nonce, "challenge": ch, "steps": strings.Split(ch, "_"), "expires_at": exp}, err
	})
}

type kioskPunchReq struct {
	Nonce  string   `json:"nonce"`
	Images []string `json:"images"`
}

type faceSettings struct {
	Accept float64 `json:"face_accept"`
	Retry  float64 `json:"face_retry"`
	Margin float64 `json:"face_margin"`
}

func loadFaceSettings(ctx context.Context, tx *sql.Tx) face.MatchPolicy {
	p := face.DefaultMatch
	var raw []byte
	if tx.QueryRowContext(ctx, `SELECT settings FROM tenants WHERE id=app_tenant()`).Scan(&raw) == nil {
		var fs faceSettings
		if json.Unmarshal(raw, &fs) == nil {
			if fs.Accept > 0 {
				p.Accept = fs.Accept
			}
			if fs.Retry > 0 {
				p.Retry = fs.Retry
			}
			if fs.Margin > 0 {
				p.Margin = fs.Margin
			}
		}
	}
	return p
}

// kioskPunch: verify the liveness challenge, identify the face among the
// outlet's staff (then the rest of the group, for staff covering a shift
// elsewhere) and record a face punch.
func (s *Server) kioskPunch(w http.ResponseWriter, r *http.Request) {
	k := kioskOf(r)
	var req kioskPunchReq
	dec := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 16<<20))
	if err := dec.Decode(&req); err != nil || req.Nonce == "" || len(req.Images) < 3 || len(req.Images) > 8 {
		fail(w, 400, "send nonce and 3–8 frames")
		return
	}
	now := time.Now()
	// Claim the nonce first (single use), outside the face-service call.
	var challenge string
	err := s.DB.Tenant(r.Context(), k.TenantID, func(tx *sql.Tx) error {
		return tx.QueryRowContext(r.Context(), `UPDATE face_challenges SET used_at=now()
			WHERE nonce=$1 AND device_id=$2 AND used_at IS NULL AND expires_at > now() RETURNING challenge`, req.Nonce, k.DeviceID).Scan(&challenge)
	})
	if err != nil {
		fail(w, http.StatusConflict, "challenge expired or already used — start again")
		return
	}
	_, frames, err := s.Face.Analyze(r.Context(), "punch", req.Images)
	if err != nil {
		fail(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	s.run(w, r, 200, func(ctx context.Context, tx *sql.Tx) (any, error) {
		live := face.CheckLiveness(frames, challenge, face.DefaultLiveness)
		lj, _ := json.Marshal(live)
		logAttempt := func(result string, d face.Decision, emp, punch any) {
			tx.ExecContext(ctx, `INSERT INTO face_attempts(tenant_id,device_id,outlet_id,result,employee_id,best_score,second_score,liveness,punch_id)
				VALUES (app_tenant(),$1,$2,$3,$4,$5,$6,$7,$8)`, k.DeviceID, k.OutletID, result, emp, d.Best, d.Second, lj, punch)
		}
		if !live.Passed {
			logAttempt("liveness_failed", face.Decision{}, nil, nil)
			return map[string]any{"result": "liveness_failed", "reason": live.Reason, "message": livenessMessage(live.Reason)}, nil
		}
		probes := face.ProbeEmbeddings(frames, 0.20)
		policy := loadFaceSettings(ctx, tx)
		cands, err := loadCandidates(ctx, tx, `AND e.outlet_id=$1`, k.OutletID)
		if err != nil {
			return nil, err
		}
		d := face.Identify(probes, cands, policy)
		otherOutlet := false
		if d.Result != "matched" {
			all, err := loadCandidates(ctx, tx, ``)
			if err != nil {
				return nil, err
			}
			if d2 := face.Identify(probes, all, policy); d2.Result == "matched" || d2.Best > d.Best {
				d, otherOutlet = d2, d2.Result == "matched"
			}
		}
		if d.Result != "matched" {
			logAttempt(d.Result, d, nil, nil)
			msg := "Face not recognised. Please try again or ask your manager."
			if d.Result == "retry" {
				msg = "Almost — please look straight at the camera and try again."
			}
			return map[string]any{"result": d.Result, "message": msg}, nil
		}
		var name, code string
		tx.QueryRowContext(ctx, `SELECT name, code FROM employees WHERE id=$1`, d.EmployeeID).Scan(&name, &code)
		// IN or OUT: odd number of punches in the last 16 hours means this one closes a pair.
		var recent int
		tx.QueryRowContext(ctx, `SELECT count(*) FROM punches WHERE employee_id=$1 AND punched_at > now() - interval '16 hours'`, d.EmployeeID).Scan(&recent)
		flags := []string{}
		if otherOutlet {
			flags = append(flags, "other_outlet")
		}
		fb, _ := json.Marshal(flags)
		var punchID string
		score := float32(d.Best)
		if err := tx.QueryRowContext(ctx, `INSERT INTO punches(tenant_id,employee_id,outlet_id,punched_at,source,device_id,face_match_score,client_punch_id,flags)
			VALUES (app_tenant(),$1,$2,$3,'face',$4,$5,$6, ARRAY(SELECT jsonb_array_elements_text($7::jsonb))) RETURNING id`,
			d.EmployeeID, k.OutletID, now, k.DeviceID, score, "kiosk:"+req.Nonce, fb).Scan(&punchID); err != nil {
			return nil, err
		}
		logAttempt("matched", d, d.EmployeeID, punchID)
		direction := "in"
		if recent%2 == 1 {
			direction = "out"
		}
		return map[string]any{"result": "matched", "employee": map[string]string{"name": name, "code": code},
			"direction": direction, "at": now, "score": d.Best, "other_outlet": otherOutlet}, nil
	})
}

func livenessMessage(reason string) string {
	switch reason {
	case "multiple_faces":
		return "One person at a time, please."
	case "not_frontal_at_start":
		return "Start by looking straight at the camera."
	case "turned_wrong_way", "challenge_not_completed":
		return "Please turn your head the way shown on screen."
	case "face_changed":
		return "Keep the same face in view throughout."
	default:
		return "Couldn't see your face clearly. Move closer and try again."
	}
}

// Recent face attempts — for tuning thresholds and reviewing suspicious tries.
func (s *Server) listFaceAttempts(w http.ResponseWriter, r *http.Request) {
	s.list(`SELECT a.at, a.result, a.best_score, a.second_score, a.liveness->>'reason' AS liveness_reason,
		e.code, e.name, o.name AS outlet, d.name AS device
		FROM face_attempts a LEFT JOIN employees e ON e.id=a.employee_id LEFT JOIN outlets o ON o.id=a.outlet_id
		LEFT JOIN kiosk_devices d ON d.id=a.device_id ORDER BY a.at DESC LIMIT 200`)(w, r)
}
