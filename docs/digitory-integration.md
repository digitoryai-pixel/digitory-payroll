# Integrating Digitory Payroll with Digitory backoffice & POS

Payroll runs as its own service with its own Postgres database. One **tenant** =
one Digitory account (brand / restaurant group). Digitory talks to it in three ways:

| Direction | Mechanism | Used for |
|---|---|---|
| Backoffice → Payroll | `POST /v1/platform/tenants` (`X-Platform-Key`) | Turn payroll on for a customer |
| Backoffice / POS → Payroll | Signed webhooks | Outlets, staff, daily service charge, POS clock-ins |
| Backoffice → Payroll | REST with the tenant API key | Read payslips, runs, journal; embed the admin UI |

## 1. Turning payroll on for a customer

```http
POST /v1/platform/tenants
X-Platform-Key: <PLATFORM_KEY>
Content-Type: application/json

{"name": "Toit Hospitality", "digitory_account_id": "acc_toit",
 "settings": {"timezone": "Asia/Kolkata", "min_face_score": 0.8}}
```

Response (shown once — store both against the Digitory account):

```json
{"tenant_id": "…", "api_key": "dp_live_…", "webhook_secret": "whsec_…"}
```

Then create the customer's company (or companies) once:

```http
POST /v1/legal-entities
Authorization: Bearer dp_live_…

{"name": "Toit Hospitality Pvt. Ltd.", "state_code": "KA", "pan": "…", "tan": "…",
 "pf_establishment_code": "KNBNG0012345000", "esi_employer_code": "…"}
```

## 2. Webhooks

```
POST /v1/integrations/digitory/webhooks
X-Digitory-Account:   acc_toit
X-Digitory-Signature: sha256=<hex HMAC-SHA256 of the raw body, key = webhook_secret>
Content-Type: application/json

{"id": "evt_01J…", "type": "staff.upserted", "occurred_at": "2026-12-08T10:00:00+05:30", "data": { … }}
```

- `id` must be unique per event; replays return `{"status":"duplicate"}` and are safe.
- Respond codes: `200` processed/duplicate, `400` bad data (don't retry), `401` bad signature, `5xx` retry with backoff.
- Send `outlet.upserted` before any staff or POS event for that outlet.

| type | data |
|---|---|
| `outlet.upserted` | `outlet_id, name, city, state_code, lat, lng, legal_entity_id?` (state drives PT/LWF; lat/lng drive the geofence) |
| `staff.upserted` | `staff_id, outlet_id, employee_code?, name, designation, department, grade, mobile, email, gender, doj, monthly_gross?` (paise; creates a 50/20/30 Basic/HRA/Special structure if none exists) |
| `staff.exited` | `staff_id, dol` |
| `pos.service_charge.daily` | `outlet_id, business_date, amount` (paise, total service charge collected that business day) |
| `pos.staff_clock` | `staff_id, outlet_id, at` (RFC3339) — POS login/logout counted as an attendance punch |

Signing example (Go):

```go
mac := hmac.New(sha256.New, []byte(webhookSecret))
mac.Write(body)
req.Header.Set("X-Digitory-Signature", "sha256="+hex.EncodeToString(mac.Sum(nil)))
```

## 3. Attendance devices and the staff app

Face terminals, biometric devices and the staff mobile app post punches in
batches (the app queues offline and syncs later):

```http
POST /v1/punches
Authorization: Bearer dp_live_…

[{"employee_code": "DG001", "punched_at": "2026-12-07T10:58:00+05:30", "source": "geo_selfie",
  "lat": 12.9784, "lng": 77.6408, "selfie_url": "https://…", "face_match_score": 0.93,
  "captured_offline": true, "client_punch_id": "app-7f3c…"}]
```

`client_punch_id` makes retries idempotent. Punches outside the outlet
geofence or below the face-match threshold are stored but flagged for review.
Sources: `face`, `biometric`, `geo_selfie`, `pos`, `manual`.

Run `POST /v1/attendance/compute {"from":"2026-12-01","to":"2026-12-07"}` (nightly
job) to turn punches into daily attendance against each employee's rostered shift.

## 4. Month end

1. `POST /v1/service-charge/pools` per outlet → distributes the month's POS service charge.
2. `POST /v1/payroll-runs {"legal_entity_id": "…", "period": "2026-12"}` → `POST /v1/payroll-runs/{id}/compute`.
3. Review in the admin UI → `POST /v1/payroll-runs/{id}/lock`.
4. Downloads: `GET /v1/payroll-runs/{id}/exports/{bank|ecr|esic|journal}`.
   The journal is a balanced entry (Salaries, PF/ESI/PT/TDS/LWF payable, Salary payable)
   for the Digitory → Tally connector.

## 5. Embedding the admin UI

The Next.js app (`web/`) calls the API server-side with the tenant key, so the
key never reaches the browser. For the first release, host one instance per
tenant behind Digitory SSO, or open it in an iframe from backoffice. Multi-tenant
SSO (a signed launch token from backoffice) is the next step — see the README roadmap.
