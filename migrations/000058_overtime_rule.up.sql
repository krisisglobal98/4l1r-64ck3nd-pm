-- Absensi (concept 2026-12-30), Tahap 4: how the hours of an overtime count. Orders and hours worked are kept by
-- ALIR_ATTENDANCE_SERVICE, which reads this at GET /pm/overtime-rules.
--
--   pm.overtime_rule   Aturan Lembur   menu pm.overtimeRule   prefix MLB
--
-- The rule of a date is the active one in force then with the latest valid_from.
--
--   workday, rest5, rest6, short   the multipliers of a kind of day (PP 35/2021 Pasal 31), in order: [{upTo, factor}], hours up to
--                                  and including upTo count factor times; the last one has upTo null and holds for every hour
--                                  after it. workday; a weekly day off or official holiday in a week of 5 or of 6 working days;
--                                  an official holiday on the shortest workday of a 6-day week
--   round_to, round_mode           minutes of an overtime are rounded to so many, down | nearest | up
--   min_minutes                    shorter is not overtime
--   day_limit, week_limit          hours, warned about; not for days off and holidays (Pasal 26)
--   meal_hours                     from so many hours on the company gives food and drink (Pasal 29)
--   late_days                      an order may be recorded until so many days after the overtime
--   exempt_grades, exempt_jabatan  codes of who is not owed overtime pay, only under the regulation exempt_basis names (Pasal 27)
CREATE TABLE pm.overtime_rule (
    id                      uuid          NOT NULL DEFAULT pm.uuid_v7(),
    tenant_id               uuid          NOT NULL DEFAULT (nullif(current_setting('app.tenant_id', true), ''))::uuid,
    code                    varchar(40)   NOT NULL,
    name                    varchar(150)  NOT NULL,
    description             varchar(500)  NULL,
    is_active               boolean       NOT NULL DEFAULT true,
    is_deleted              boolean       NOT NULL DEFAULT false,
    state                   varchar(20)   NULL,
    status                  varchar(20)   NULL,
    remark                  varchar(500)  NULL,
    approval_level_required integer       NULL,
    approved_at             timestamptz   NULL,
    approved_by             uuid          NULL,
    valid_from              date          NULL,
    valid_to                date          NULL,
    created_at              timestamptz   NOT NULL DEFAULT now(),
    created_by              uuid          NOT NULL,
    updated_at              timestamptz   NULL,
    updated_by              uuid          NULL,
    deleted_at              timestamptz   NULL,
    deleted_by              uuid          NULL,
    version                 integer       NOT NULL DEFAULT 1,
    workday                 jsonb         NOT NULL,
    rest5                   jsonb         NOT NULL,
    rest6                   jsonb         NOT NULL,
    short                   jsonb         NOT NULL,
    round_to                integer       NOT NULL DEFAULT 1,
    round_mode              varchar(10)   NOT NULL DEFAULT 'down',
    min_minutes             integer       NOT NULL DEFAULT 0,
    day_limit               numeric(4, 1) NOT NULL DEFAULT 4,
    week_limit              numeric(4, 1) NOT NULL DEFAULT 18,
    meal_hours              numeric(4, 1) NOT NULL DEFAULT 4,
    late_days               integer       NOT NULL DEFAULT 0,
    exempt_grades           varchar(40)[] NOT NULL DEFAULT '{}',
    exempt_jabatan          varchar(40)[] NOT NULL DEFAULT '{}',
    exempt_basis            varchar(200)  NULL,
    legal_basis             varchar(200)  NULL,
    CONSTRAINT overtime_rule_pkey PRIMARY KEY (id),
    CONSTRAINT overtime_rule_code_check CHECK (code ~ '^[A-Za-z0-9][A-Za-z0-9_-]*$'),
    CONSTRAINT overtime_rule_name_check CHECK (btrim(name) <> ''),
    CONSTRAINT overtime_rule_approval_level_check CHECK (approval_level_required IS NULL OR approval_level_required >= 1),
    CONSTRAINT overtime_rule_validity_check CHECK (valid_from IS NULL OR valid_to IS NULL OR valid_to >= valid_from),
    CONSTRAINT overtime_rule_delete_audit_check CHECK (is_deleted = (deleted_at IS NOT NULL) AND (NOT is_deleted OR deleted_by IS NOT NULL)),
    CONSTRAINT overtime_rule_tiers_check CHECK (jsonb_typeof(workday) = 'array' AND jsonb_typeof(rest5) = 'array' AND jsonb_typeof(rest6) = 'array' AND jsonb_typeof(short) = 'array'),
    CONSTRAINT overtime_rule_round_check CHECK (round_to BETWEEN 1 AND 60 AND 60 % round_to = 0 AND round_mode IN ('down', 'nearest', 'up') AND min_minutes BETWEEN 0 AND 240),
    CONSTRAINT overtime_rule_limit_check CHECK (day_limit > 0 AND week_limit >= day_limit AND meal_hours > 0 AND late_days BETWEEN 0 AND 31),
    CONSTRAINT overtime_rule_exempt_check CHECK ((cardinality(exempt_grades) + cardinality(exempt_jabatan) > 0) = (exempt_basis IS NOT NULL))
);
CREATE UNIQUE INDEX overtime_rule_code_ci ON pm.overtime_rule (tenant_id, lower(code));
CREATE UNIQUE INDEX overtime_rule_name_live ON pm.overtime_rule (tenant_id, lower(name)) WHERE NOT is_deleted;
CREATE INDEX idx_overtime_rule_active ON pm.overtime_rule (tenant_id, is_active, is_deleted);

ALTER TABLE pm.overtime_rule ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON pm.overtime_rule USING (tenant_id = (SELECT nullif(current_setting('app.tenant_id', true), '')::uuid))
    WITH CHECK (tenant_id = (SELECT nullif(current_setting('app.tenant_id', true), '')::uuid));

INSERT INTO pm.code_prefix (tenant_id, code, name, prefix, digits, created_by)
SELECT t.tenant_id, 'overtime_rule', 'Aturan Lembur', 'MLB', 3, '00000000-0000-7000-8000-000000000000'
FROM (SELECT DISTINCT tenant_id FROM pm.code_prefix) t
WHERE NOT EXISTS (SELECT 1 FROM pm.code_prefix p WHERE p.tenant_id = t.tenant_id AND lower(p.code) = 'overtime_rule');

DO $$ BEGIN
    IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'alir_pm_app') THEN
        GRANT SELECT, INSERT, UPDATE, DELETE ON pm.overtime_rule TO alir_pm_app;
    END IF;
END $$;
