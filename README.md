# Digitory Payroll

Multi-tenant payroll and attendance for restaurants, built to plug into the
Digitory backoffice and POS. Go + PostgreSQL API, Next.js admin UI.

**What it does**

- **Multi-tenant by design.** Every table is protected by Postgres row-level security (RLS). Each request runs in a transaction scoped to one tenant, so one restaurant group can never see another's data, even if a query is wrong.
- **India compliance (rules as of Dec 2026):**
  - Code on Wages 50% wage rule (in force 21 Nov 2025).
  - EPF/EPS/EDLI with the **₹25,000 ceiling from 17 Sep 2026**, splitting the September 2026 wage month into the periods before and after the change, as EPFO requires.
  - ESI at 0.75% + 3.25%, with the ₹21,000 ceiling, contribution-period continuity and the ₹176/day exemption.
  - State Professional Tax: KA, MH (gender-specific slabs), TG, AP, WB, GJ, and TN (half-yearly).
  - Labour Welfare Fund: KA and MH.
  - TDS on salary under s.392 of the Income-tax Act 2025, new regime by default, with the ₹12L rebate and marginal relief. Old regime is supported.
- **Restaurant attendance:**
  - Split shifts (lunch and dinner) and night shifts that cross midnight.
  - Punches from face terminals, biometric devices, the geo-selfie app (with an offline queue) and POS logins.
  - Geofence and face-match flags, late marks, overtime paid at twice the ordinary wage rate, week-offs and holidays, and manager overrides.
- **In-house face attendance:**
  - YuNet and SFace models, both licensed for commercial use. No third-party biometric API is used and no photos are stored.
  - Outlet tablet kiosk with a random head-turn liveness challenge.
  - Webcam enrolment with recorded consent and duplicate-face detection.
  - Templates are erased on exit. See `docs/face-attendance.md`.
- **Service charge:** pooled daily from the Digitory POS and split by grade points × days present, with a configurable house share. Rounding remainders are assigned so the split always adds up exactly.
- **Month end:**
  - Payslips in Digitory branding.
  - Bank transfer CSV, EPFO ECR, ESIC upload file.
  - A balanced accounting journal for Tally.

## Layout

```
backend/
  cmd/api            HTTP service (Go 1.24, net/http, database/sql + pgx)
  cmd/demogen        builds the UI demo dataset using the real engines
  internal/compliance  PF, ESI, PT, LWF, TDS, 50% wage rule (pure, tested)
  internal/attendance  shift + punch engine (pure, tested)
  internal/servicecharge  pool distribution (pure, tested)
  internal/payroll     payslip engine (pure, tested)
  internal/exports     ECR, ESIC, bank CSV, journal (pure, tested)
  internal/api         REST handlers, Digitory webhooks, payslip HTML
  internal/db          migrations (embedded) + tenant-scoped transactions
  internal/face        face matching, liveness challenge, enrolment checks (pure, tested)
  cmd/faceeval         accuracy / spoof evaluation against a running face service
face-service/          Python + OpenCV face detection & embeddings (stateless)
web/                   Next.js 16 admin UI + /kiosk tablet app (Digitory branded)
docs/digitory-integration.md   how backoffice & POS connect
docs/face-attendance.md        face recognition design, thresholds, limits
```

## Run locally

```bash
docker compose up -d db
cd backend && go mod tidy            # fetches pgx
DATABASE_URL=postgres://payroll:payroll@localhost:5432/payroll?sslmode=disable \
PLATFORM_KEY=dev-platform-key go run ./cmd/api      # :8080, migrates on start

# provision a tenant
curl -s -X POST localhost:8080/v1/platform/tenants -H 'X-Platform-Key: dev-platform-key' \
  -d '{"name":"Toit Hospitality","digitory_account_id":"acc_toit"}'

cd ../web && npm install
PAYROLL_API_URL=http://localhost:8080 PAYROLL_API_KEY=dp_live_… npm run dev   # :3001
```

Without `PAYROLL_API_URL` the UI runs in **demo mode**: November 2026 sample
data for 3 outlets and 12 staff, every figure computed by the real Go engines.

Or run everything: `PLATFORM_KEY=… FACE_SERVICE_KEY=… docker compose up --build`.
Tablet kiosk: open `/kiosk` and enter a device token from the Face attendance page.

## Tests

```bash
cd backend && go test ./internal/...
cd face-service && FACE_TEST_DIR=/path/to/faces pytest -q
```

The tests cover:

- PF before, after and across the 17 Sep 2026 ceiling change, the age-58 EPS cut-off and "on actual wages".
- ESI ceiling, contribution-period continuity and the daily-wage exemption.
- PT for each state, including February top-ups and Tamil Nadu's half-yearly cycle.
- New-regime tax: rebate, marginal relief, and ₹13L income giving ₹78,000 tax.
- Split and night shifts, double-tap punches and geofences.
- Exact-sum service-charge distribution, ECR format and journal balance.

## Before go-live (compliance sign-off)

Statutory tables live in `backend/internal/compliance` with effective dates. Have
a payroll CA verify before the first live run:

- PT slabs for every state you operate in. The seeded table is marked VERIFY. Karnataka's ₹25,000 threshold and February top-ups vary by year.
- LWF amounts and due months for KA and MH. Add other states as needed.
- The service charge treatment. Default: included in ESI wages and taxable, excluded from PF wages. Confirm against your client's employment terms.
- TY 2027-28 tax slabs after the February 2027 budget. Add them as a new regime table.

## Roadmap

- [ ] Leave policies & balances (currently leave = attendance override)
- [ ] Full & final settlement, gratuity, bonus (Payment of Bonus / Code on Wages)
- [ ] Form 130 (old Form 16), Form 138 TDS return export
- [ ] Bank-specific transfer templates (HDFC, ICICI, Axis) + payout via PG partner
- [ ] Signed launch-token SSO from Digitory backoffice; multi-tenant hosted UI
- [ ] Staff app: payslips, attendance, selfie punch (offline-first)
- [ ] Passive anti-spoof model (MiniFASNet) as a second liveness layer; IR-camera kiosk option
- [ ] Face punch from the staff app (1:1 verify + geofence)
