-- Digitory Payroll — initial schema
-- Multitenancy: every business table carries tenant_id and is protected by
-- Postgres row-level security. The API sets `app.tenant_id` per transaction;
-- platform operations (tenant provisioning, webhook routing) set `app.bypass_rls`.

CREATE EXTENSION IF NOT EXISTS pgcrypto;

-- ---------------------------------------------------------------------------
-- Tenancy
-- ---------------------------------------------------------------------------
CREATE TABLE tenants (
    id                   uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    name                 text NOT NULL,
    digitory_account_id  text UNIQUE,              -- Digitory backoffice account / brand id
    webhook_secret       text NOT NULL,            -- HMAC secret for Digitory -> payroll webhooks
    settings             jsonb NOT NULL DEFAULT '{}'::jsonb,
    created_at           timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE api_keys (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id   uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    name        text NOT NULL,
    prefix      text NOT NULL,                     -- first chars, shown in UI
    key_hash    text NOT NULL UNIQUE,              -- sha256 of the full key
    created_at  timestamptz NOT NULL DEFAULT now(),
    revoked_at  timestamptz
);

-- A brand can run several companies (GSTIN / PF / ESI registrations).
CREATE TABLE legal_entities (
    id                     uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id              uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    name                   text NOT NULL,
    pan                    text,
    tan                    text,
    pf_establishment_code  text,
    esi_employer_code      text,
    state_code             text NOT NULL,          -- registered office state, e.g. KA
    pf_covered             boolean NOT NULL DEFAULT true,
    esi_covered            boolean NOT NULL DEFAULT true,
    created_at             timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE outlets (
    id                  uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id           uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    legal_entity_id     uuid REFERENCES legal_entities(id),
    name                text NOT NULL,
    city                text,
    state_code          text NOT NULL,             -- drives PT / LWF
    digitory_outlet_id  text,
    geo_lat             double precision,
    geo_lng             double precision,
    geo_radius_m        integer NOT NULL DEFAULT 150,
    active              boolean NOT NULL DEFAULT true,
    created_at          timestamptz NOT NULL DEFAULT now(),
    UNIQUE (tenant_id, digitory_outlet_id)
);

-- ---------------------------------------------------------------------------
-- People
-- ---------------------------------------------------------------------------
CREATE TABLE employees (
    id                  uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id           uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    legal_entity_id     uuid REFERENCES legal_entities(id),
    outlet_id           uuid REFERENCES outlets(id),
    code                text NOT NULL,
    name                text NOT NULL,
    gender              text CHECK (gender IN ('M','F','O')),
    dob                 date,
    doj                 date NOT NULL,
    dol                 date,
    designation         text,
    department          text,                      -- kitchen / service / bar / housekeeping ...
    grade               text,                      -- drives service-charge points
    mobile              text,
    email               text,
    pan                 text,
    uan                 text,
    esi_ip_number       text,
    bank_account        text,
    bank_ifsc           text,
    tax_regime          text NOT NULL DEFAULT 'new' CHECK (tax_regime IN ('new','old')),
    old_regime_deductions_annual bigint NOT NULL DEFAULT 0, -- paise; 80C etc. when on old regime
    pf_applicable       boolean NOT NULL DEFAULT true,
    pf_on_actual_wages  boolean NOT NULL DEFAULT false, -- contribute above the ceiling
    eps_eligible        boolean NOT NULL DEFAULT true,
    esi_applicable      boolean NOT NULL DEFAULT true,
    is_pwd              boolean NOT NULL DEFAULT false, -- person with disability (ESI ceiling 25k)
    ot_eligible         boolean NOT NULL DEFAULT true,  -- managers/supervisors usually not
    face_template_ref   text,                      -- id in the face-recognition provider
    digitory_staff_id   text,
    status              text NOT NULL DEFAULT 'active' CHECK (status IN ('active','notice','exited')),
    created_at          timestamptz NOT NULL DEFAULT now(),
    updated_at          timestamptz NOT NULL DEFAULT now(),
    UNIQUE (tenant_id, code),
    UNIQUE (tenant_id, digitory_staff_id)
);
CREATE INDEX employees_outlet_idx ON employees (tenant_id, outlet_id);

-- Effective-dated salary structure. components = [{code,name,monthly,is_wage}]
-- is_wage marks Basic / DA / Retaining allowance ("wages" under the Code on Wages).
CREATE TABLE salary_structures (
    id              uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id       uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    employee_id     uuid NOT NULL REFERENCES employees(id) ON DELETE CASCADE,
    effective_from  date NOT NULL,
    components      jsonb NOT NULL,
    created_at      timestamptz NOT NULL DEFAULT now(),
    UNIQUE (employee_id, effective_from)
);

-- ---------------------------------------------------------------------------
-- Attendance
-- ---------------------------------------------------------------------------
-- segments = [{"start":"10:00","end":"15:00"},{"start":"18:30","end":"23:30"}]
CREATE TABLE shifts (
    id                    uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id             uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    outlet_id             uuid REFERENCES outlets(id),
    name                  text NOT NULL,
    segments              jsonb NOT NULL,
    grace_minutes         integer NOT NULL DEFAULT 10,
    half_day_minutes      integer NOT NULL DEFAULT 240,
    full_day_minutes      integer NOT NULL DEFAULT 450,
    ot_threshold_minutes  integer NOT NULL DEFAULT 30,  -- OT only counts beyond schedule + this
    created_at            timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE rosters (
    tenant_id    uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    employee_id  uuid NOT NULL REFERENCES employees(id) ON DELETE CASCADE,
    work_date    date NOT NULL,
    shift_id     uuid REFERENCES shifts(id),
    is_week_off  boolean NOT NULL DEFAULT false,
    PRIMARY KEY (employee_id, work_date)
);

CREATE TABLE holidays (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id   uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    outlet_id   uuid REFERENCES outlets(id),       -- NULL = all outlets
    holiday_on  date NOT NULL,
    name        text NOT NULL
);

CREATE TABLE punches (
    id                uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id         uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    employee_id       uuid NOT NULL REFERENCES employees(id) ON DELETE CASCADE,
    outlet_id         uuid REFERENCES outlets(id),
    punched_at        timestamptz NOT NULL,
    source            text NOT NULL CHECK (source IN ('face','biometric','geo_selfie','pos','manual')),
    device_id         text,
    lat               double precision,
    lng               double precision,
    selfie_url        text,
    face_match_score  real,
    captured_offline  boolean NOT NULL DEFAULT false,
    client_punch_id   text,                        -- idempotency key from device / app
    flags             text[] NOT NULL DEFAULT '{}',
    created_at        timestamptz NOT NULL DEFAULT now(),
    UNIQUE (tenant_id, client_punch_id)
);
CREATE INDEX punches_emp_time_idx ON punches (employee_id, punched_at);

CREATE TABLE attendance_days (
    tenant_id       uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    employee_id     uuid NOT NULL REFERENCES employees(id) ON DELETE CASCADE,
    work_date       date NOT NULL,
    shift_id        uuid REFERENCES shifts(id),
    status          text NOT NULL CHECK (status IN ('P','HD','A','WO','H','L')),
    first_in        timestamptz,
    last_out        timestamptz,
    worked_minutes  integer NOT NULL DEFAULT 0,
    late_minutes    integer NOT NULL DEFAULT 0,
    ot_minutes      integer NOT NULL DEFAULT 0,
    flags           text[] NOT NULL DEFAULT '{}',
    overridden_by   text,                          -- manager override (leave, regularisation)
    computed_at     timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (employee_id, work_date)
);

-- ---------------------------------------------------------------------------
-- Service charge
-- ---------------------------------------------------------------------------
CREATE TABLE service_charge_grade_points (
    tenant_id  uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    grade      text NOT NULL,
    points     numeric(6,2) NOT NULL,
    PRIMARY KEY (tenant_id, grade)
);

CREATE TABLE service_charge_pools (
    id              uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id       uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    outlet_id       uuid NOT NULL REFERENCES outlets(id),
    period          date NOT NULL,                 -- first day of month
    gross_amount    bigint NOT NULL DEFAULT 0,     -- paise collected at POS
    retention_bps   integer NOT NULL DEFAULT 0,    -- house retention, basis points
    method          text NOT NULL DEFAULT 'points' CHECK (method IN ('points','equal_per_day')),
    status          text NOT NULL DEFAULT 'open' CHECK (status IN ('open','distributed','paid')),
    created_at      timestamptz NOT NULL DEFAULT now(),
    UNIQUE (outlet_id, period)
);

CREATE TABLE service_charge_daily (
    tenant_id      uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    outlet_id      uuid NOT NULL REFERENCES outlets(id),
    business_date  date NOT NULL,
    amount         bigint NOT NULL,                -- paise
    source         text NOT NULL DEFAULT 'digitory_pos',
    PRIMARY KEY (outlet_id, business_date)
);

CREATE TABLE service_charge_allocations (
    pool_id       uuid NOT NULL REFERENCES service_charge_pools(id) ON DELETE CASCADE,
    tenant_id     uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    employee_id   uuid NOT NULL REFERENCES employees(id),
    days_present  numeric(5,1) NOT NULL,
    points        numeric(10,2) NOT NULL,
    amount        bigint NOT NULL,
    PRIMARY KEY (pool_id, employee_id)
);

-- ---------------------------------------------------------------------------
-- Payroll
-- ---------------------------------------------------------------------------
CREATE TABLE payroll_runs (
    id               uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id        uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    legal_entity_id  uuid NOT NULL REFERENCES legal_entities(id),
    period           date NOT NULL,                -- first day of month
    status           text NOT NULL DEFAULT 'draft' CHECK (status IN ('draft','computed','locked','paid')),
    totals           jsonb NOT NULL DEFAULT '{}'::jsonb,
    created_at       timestamptz NOT NULL DEFAULT now(),
    computed_at      timestamptz,
    locked_at        timestamptz,
    UNIQUE (legal_entity_id, period)
);

CREATE TABLE payslips (
    id               uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id        uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    run_id           uuid NOT NULL REFERENCES payroll_runs(id) ON DELETE CASCADE,
    employee_id      uuid NOT NULL REFERENCES employees(id),
    days_in_month    integer NOT NULL,
    payable_days     numeric(5,1) NOT NULL,
    lop_days         numeric(5,1) NOT NULL,
    ot_minutes       integer NOT NULL DEFAULT 0,
    earnings         jsonb NOT NULL,               -- [{code,name,amount}]
    deductions       jsonb NOT NULL,
    employer         jsonb NOT NULL,               -- employer contributions
    statutory        jsonb NOT NULL,               -- wage bases used (pf_wages, esi_wages ...)
    gross            bigint NOT NULL,
    total_deductions bigint NOT NULL,
    net              bigint NOT NULL,
    created_at       timestamptz NOT NULL DEFAULT now(),
    UNIQUE (run_id, employee_id)
);
CREATE INDEX payslips_emp_idx ON payslips (employee_id);

-- One-off inputs for a period: advances, arrears, incentives, canteen recovery ...
CREATE TABLE payroll_adjustments (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id    uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    employee_id  uuid NOT NULL REFERENCES employees(id) ON DELETE CASCADE,
    period       date NOT NULL,
    kind         text NOT NULL CHECK (kind IN ('earning','deduction')),
    code         text NOT NULL,
    name         text NOT NULL,
    amount       bigint NOT NULL,
    taxable      boolean NOT NULL DEFAULT true,
    created_at   timestamptz NOT NULL DEFAULT now()
);

-- ---------------------------------------------------------------------------
-- Integration & audit
-- ---------------------------------------------------------------------------
CREATE TABLE webhook_events (
    tenant_id    uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    event_id     text NOT NULL,
    type         text NOT NULL,
    payload      jsonb NOT NULL,
    received_at  timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (tenant_id, event_id)
);

CREATE TABLE audit_log (
    id          bigserial PRIMARY KEY,
    tenant_id   uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    actor       text NOT NULL,
    action      text NOT NULL,
    entity      text NOT NULL,
    entity_id   text,
    detail      jsonb,
    at          timestamptz NOT NULL DEFAULT now()
);

-- ---------------------------------------------------------------------------
-- Row-level security
-- ---------------------------------------------------------------------------
CREATE OR REPLACE FUNCTION app_tenant() RETURNS uuid
LANGUAGE sql STABLE AS $$
    SELECT NULLIF(current_setting('app.tenant_id', true), '')::uuid
$$;

CREATE OR REPLACE FUNCTION app_bypass() RETURNS boolean
LANGUAGE sql STABLE AS $$
    SELECT coalesce(current_setting('app.bypass_rls', true), '') = 'on'
$$;

DO $$
DECLARE t text;
BEGIN
    FOREACH t IN ARRAY ARRAY[
        'api_keys','legal_entities','outlets','employees','salary_structures','shifts',
        'rosters','holidays','punches','attendance_days','service_charge_grade_points',
        'service_charge_pools','service_charge_daily','service_charge_allocations',
        'payroll_runs','payslips','payroll_adjustments','webhook_events','audit_log'
    ] LOOP
        EXECUTE format('ALTER TABLE %I ENABLE ROW LEVEL SECURITY', t);
        EXECUTE format('ALTER TABLE %I FORCE ROW LEVEL SECURITY', t);
        EXECUTE format(
            'CREATE POLICY tenant_isolation ON %I USING (app_bypass() OR tenant_id = app_tenant()) '
            'WITH CHECK (app_bypass() OR tenant_id = app_tenant())', t);
    END LOOP;
END $$;

ALTER TABLE tenants ENABLE ROW LEVEL SECURITY;
ALTER TABLE tenants FORCE ROW LEVEL SECURITY;
CREATE POLICY tenant_self ON tenants USING (app_bypass() OR id = app_tenant())
    WITH CHECK (app_bypass());
