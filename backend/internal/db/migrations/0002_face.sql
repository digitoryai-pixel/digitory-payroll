-- In-house face recognition: consent, templates, kiosk devices, liveness
-- challenges and an attempt log for threshold tuning and security review.
-- Images are never stored; only 128-d SFace embeddings (float32, 512 bytes).

ALTER TABLE employees
    ADD COLUMN face_consent_at        timestamptz,
    ADD COLUMN face_consent_by        text,          -- who recorded the consent (manager / self via app)
    ADD COLUMN face_consent_version   text,          -- version of the notice shown (DPDP Act 2023)
    ADD COLUMN face_withdrawn_at      timestamptz;

CREATE TABLE face_templates (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id    uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    employee_id  uuid NOT NULL REFERENCES employees(id) ON DELETE CASCADE,
    model        text NOT NULL,                     -- e.g. sface_2021dec; re-enrol on model change
    embedding    bytea NOT NULL,                    -- 128 x float32 little-endian, L2-normalised
    quality      jsonb NOT NULL DEFAULT '{}'::jsonb,
    created_at   timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX face_templates_emp_idx ON face_templates (employee_id);

CREATE TABLE kiosk_devices (
    id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id     uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    outlet_id     uuid NOT NULL REFERENCES outlets(id),
    name          text NOT NULL,
    token_hash    text NOT NULL UNIQUE,
    prefix        text NOT NULL,
    created_at    timestamptz NOT NULL DEFAULT now(),
    last_seen_at  timestamptz,
    revoked_at    timestamptz
);

CREATE TABLE face_challenges (
    nonce        text PRIMARY KEY,
    tenant_id    uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    device_id    uuid NOT NULL REFERENCES kiosk_devices(id) ON DELETE CASCADE,
    challenge    text NOT NULL,
    expires_at   timestamptz NOT NULL,
    used_at      timestamptz
);

CREATE TABLE face_attempts (
    id            bigserial PRIMARY KEY,
    tenant_id     uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    device_id     uuid REFERENCES kiosk_devices(id) ON DELETE SET NULL,
    outlet_id     uuid REFERENCES outlets(id),
    at            timestamptz NOT NULL DEFAULT now(),
    result        text NOT NULL,                   -- matched | retry | unknown | liveness_failed | no_face
    employee_id   uuid REFERENCES employees(id) ON DELETE SET NULL,
    best_score    real,
    second_score  real,
    liveness      jsonb,
    punch_id      uuid REFERENCES punches(id) ON DELETE SET NULL
);
CREATE INDEX face_attempts_at_idx ON face_attempts (tenant_id, at DESC);

DO $$
DECLARE t text;
BEGIN
    FOREACH t IN ARRAY ARRAY['face_templates','kiosk_devices','face_challenges','face_attempts'] LOOP
        EXECUTE format('ALTER TABLE %I ENABLE ROW LEVEL SECURITY', t);
        EXECUTE format('ALTER TABLE %I FORCE ROW LEVEL SECURITY', t);
        EXECUTE format(
            'CREATE POLICY tenant_isolation ON %I USING (app_bypass() OR tenant_id = app_tenant()) '
            'WITH CHECK (app_bypass() OR tenant_id = app_tenant())', t);
    END LOOP;
END $$;
