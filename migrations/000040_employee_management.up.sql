-- Employee Management, stage 0 (concept 2026-12-04, decisions E1–E18): the Portal Master side of the module.
--   Jenis Hubungan Kerja (pm.employment_status, menu pm.employmentStatus): the former "Status Kepegawaian", renamed. It
--     now holds only kinds of employment (permanent, fixed-term, daily, internship, outsourced); a probation period is a
--     date of the employment in Employee Management, not a kind.
--   Lokasi Kerja (pm.work_location, menu pm.workLocation): where people work — a head office, a branch, a plantation or
--     mill site — with the Gedung that belong to it (a building belongs to one location at most).
--   Alasan Perubahan (pm.change_reason, menu pm.changeReason): why an assignment, an employment status or an employment
--     changes (mutasi, promosi, mengundurkan diri, …), and whether a leaving is voluntary (turnover reports).
--   Karyawan (pm.employee) gets the preferred name, the work location, the lifecycle state and the end date. The state
--     is Employee Management's (candidate, active, leaving, left); is_active follows it. While a company keeps its
--     employees in Portal Master (System Parameter EMPLOYEE_SOURCE = PM, the default) the state follows is_active.

-- ---------------------------------------------------------------- Jenis Hubungan Kerja
ALTER TABLE pm.employment_status
    ADD COLUMN category          varchar(12) NOT NULL DEFAULT 'contract', -- permanent | contract | daily | intern | outsourced
    ADD COLUMN requires_end_date boolean     NOT NULL DEFAULT false;      -- an employment of this kind has an end date
UPDATE pm.employment_status SET category = CASE
        WHEN is_permanent THEN 'permanent'
        WHEN name ILIKE '%harian%' OR lower(code) = 'bhl' THEN 'daily'
        WHEN name ILIKE '%magang%' OR name ILIKE '%intern%' THEN 'intern'
        WHEN name ILIKE '%alih daya%' OR name ILIKE '%outsourc%' THEN 'outsourced'
        ELSE 'contract' END;
UPDATE pm.employment_status SET requires_end_date = (category IN ('contract', 'intern') AND contract_months > 0);
ALTER TABLE pm.employment_status
    ADD CONSTRAINT employment_status_category_check CHECK (category IN ('permanent', 'contract', 'daily', 'intern', 'outsourced')),
    ADD CONSTRAINT employment_status_category_permanent_check CHECK (is_permanent = (category = 'permanent'));
UPDATE pm.code_prefix SET name = 'Jenis Hubungan Kerja' WHERE lower(code) = 'employment_status';

-- ---------------------------------------------------------------- Lokasi Kerja
CREATE TABLE pm.work_location (
    id                      uuid         NOT NULL DEFAULT pm.uuid_v7(),
    tenant_id               uuid         NOT NULL DEFAULT (nullif(current_setting('app.tenant_id', true), ''))::uuid,
    code                    varchar(40)  NOT NULL,
    name                    varchar(150) NOT NULL,
    description             varchar(500) NULL,
    is_active               boolean      NOT NULL DEFAULT true,
    is_deleted              boolean      NOT NULL DEFAULT false,
    state                   varchar(20)  NULL,
    status                  varchar(20)  NULL,
    remark                  varchar(500) NULL,
    approval_level_required integer      NULL,
    approved_at             timestamptz  NULL,
    approved_by             uuid         NULL,
    valid_from              date         NULL,
    valid_to                date         NULL,
    created_at              timestamptz  NOT NULL DEFAULT now(),
    created_by              uuid         NOT NULL,
    updated_at              timestamptz  NULL,
    updated_by              uuid         NULL,
    deleted_at              timestamptz  NULL,
    deleted_by              uuid         NULL,
    version                 integer      NOT NULL DEFAULT 1,
    kind                    varchar(12)  NOT NULL DEFAULT 'office', -- head_office | office | site | plant | warehouse | remote | other
    city_id                 uuid         NULL,
    address                 varchar(500) NULL,
    org_unit_id             uuid         NULL,                      -- the unit the location belongs to (optional)
    CONSTRAINT work_location_pkey PRIMARY KEY (id),
    CONSTRAINT work_location_code_check CHECK (code ~ '^[A-Za-z0-9][A-Za-z0-9_-]*$'),
    CONSTRAINT work_location_name_check CHECK (btrim(name) <> ''),
    CONSTRAINT work_location_approval_level_check CHECK (approval_level_required IS NULL OR approval_level_required >= 1),
    CONSTRAINT work_location_validity_check CHECK (valid_from IS NULL OR valid_to IS NULL OR valid_to >= valid_from),
    CONSTRAINT work_location_delete_audit_check CHECK (is_deleted = (deleted_at IS NOT NULL) AND (NOT is_deleted OR deleted_by IS NOT NULL)),
    CONSTRAINT work_location_kind_check CHECK (kind IN ('head_office', 'office', 'site', 'plant', 'warehouse', 'remote', 'other')),
    CONSTRAINT work_location_city_fk FOREIGN KEY (city_id) REFERENCES pm.city (id),
    CONSTRAINT work_location_unit_fk FOREIGN KEY (org_unit_id) REFERENCES pm.org_unit (id)
);
CREATE UNIQUE INDEX work_location_code_ci ON pm.work_location (tenant_id, lower(code));
CREATE UNIQUE INDEX work_location_name_live ON pm.work_location (tenant_id, lower(name)) WHERE NOT is_deleted;
CREATE INDEX idx_work_location_active ON pm.work_location (tenant_id, is_active, is_deleted);
CREATE INDEX idx_work_location_city ON pm.work_location (city_id);
CREATE INDEX idx_work_location_unit ON pm.work_location (org_unit_id);

-- The buildings of a location (a building is in one location at most).
CREATE TABLE pm.work_location_building (
    tenant_id               uuid         NOT NULL DEFAULT (nullif(current_setting('app.tenant_id', true), ''))::uuid,
    work_location_id        uuid         NOT NULL,
    building_id             uuid         NOT NULL,
    seq                     smallint     NOT NULL,
    CONSTRAINT work_location_building_pkey PRIMARY KEY (work_location_id, building_id),
    CONSTRAINT work_location_building_location_fk FOREIGN KEY (work_location_id) REFERENCES pm.work_location (id) ON DELETE CASCADE,
    CONSTRAINT work_location_building_building_fk FOREIGN KEY (building_id) REFERENCES pm.building (id)
);
CREATE UNIQUE INDEX work_location_building_once ON pm.work_location_building (building_id);

-- ---------------------------------------------------------------- Alasan Perubahan
CREATE TABLE pm.change_reason (
    id                      uuid         NOT NULL DEFAULT pm.uuid_v7(),
    tenant_id               uuid         NOT NULL DEFAULT (nullif(current_setting('app.tenant_id', true), ''))::uuid,
    code                    varchar(40)  NOT NULL,
    name                    varchar(150) NOT NULL,
    description             varchar(500) NULL,
    is_active               boolean      NOT NULL DEFAULT true,
    is_deleted              boolean      NOT NULL DEFAULT false,
    state                   varchar(20)  NULL,
    status                  varchar(20)  NULL,
    remark                  varchar(500) NULL,
    approval_level_required integer      NULL,
    approved_at             timestamptz  NULL,
    approved_by             uuid         NULL,
    valid_from              date         NULL,
    valid_to                date         NULL,
    created_at              timestamptz  NOT NULL DEFAULT now(),
    created_by              uuid         NOT NULL,
    updated_at              timestamptz  NULL,
    updated_by              uuid         NULL,
    deleted_at              timestamptz  NULL,
    deleted_by              uuid         NULL,
    version                 integer      NOT NULL DEFAULT 1,
    event                   varchar(12)  NOT NULL,                -- assignment | status | exit | correction
    voluntary               boolean      NULL,                    -- exit only: the employee chose to leave (turnover)
    requires_document       boolean      NOT NULL DEFAULT false,  -- a decree or letter must be attached
    CONSTRAINT change_reason_pkey PRIMARY KEY (id),
    CONSTRAINT change_reason_code_check CHECK (code ~ '^[A-Za-z0-9][A-Za-z0-9_-]*$'),
    CONSTRAINT change_reason_name_check CHECK (btrim(name) <> ''),
    CONSTRAINT change_reason_approval_level_check CHECK (approval_level_required IS NULL OR approval_level_required >= 1),
    CONSTRAINT change_reason_validity_check CHECK (valid_from IS NULL OR valid_to IS NULL OR valid_to >= valid_from),
    CONSTRAINT change_reason_delete_audit_check CHECK (is_deleted = (deleted_at IS NOT NULL) AND (NOT is_deleted OR deleted_by IS NOT NULL)),
    CONSTRAINT change_reason_event_check CHECK (event IN ('assignment', 'status', 'exit', 'correction')),
    CONSTRAINT change_reason_voluntary_check CHECK ((event = 'exit') = (voluntary IS NOT NULL))
);
CREATE UNIQUE INDEX change_reason_code_ci ON pm.change_reason (tenant_id, lower(code));
CREATE UNIQUE INDEX change_reason_name_live ON pm.change_reason (tenant_id, event, lower(name)) WHERE NOT is_deleted;
CREATE INDEX idx_change_reason_active ON pm.change_reason (tenant_id, is_active, is_deleted);

-- ---------------------------------------------------------------- Karyawan
ALTER TABLE pm.employee
    ADD COLUMN preferred_name   varchar(60)  NULL,                       -- the name people use (directory, greetings)
    ADD COLUMN work_location_id uuid         NULL,
    ADD COLUMN lifecycle_state  varchar(12)  NOT NULL DEFAULT 'active',  -- candidate | active | leaving | left
    ADD COLUMN end_date         date         NULL;                       -- the last day of the employment
UPDATE pm.employee SET lifecycle_state = CASE WHEN is_active THEN 'active' ELSE 'left' END;
ALTER TABLE pm.employee
    ADD CONSTRAINT employee_work_location_fk FOREIGN KEY (work_location_id) REFERENCES pm.work_location (id),
    ADD CONSTRAINT employee_lifecycle_check CHECK (lifecycle_state IN ('candidate', 'active', 'leaving', 'left')),
    -- A deleted record is inactive whatever its state was.
    ADD CONSTRAINT employee_lifecycle_active_check CHECK (is_deleted OR is_active = (lifecycle_state IN ('active', 'leaving'))),
    ADD CONSTRAINT employee_end_date_check CHECK (end_date IS NULL OR join_date IS NULL OR end_date >= join_date),
    ADD CONSTRAINT employee_preferred_name_check CHECK (preferred_name IS NULL OR btrim(preferred_name) <> '');
CREATE INDEX idx_employee_work_location ON pm.employee (work_location_id);
CREATE INDEX idx_employee_lifecycle ON pm.employee (tenant_id, lifecycle_state);

-- ---------------------------------------------------------------- Tenancy, code prefixes, grants
DO $$
DECLARE t text;
BEGIN
    FOREACH t IN ARRAY ARRAY['work_location', 'work_location_building', 'change_reason'] LOOP
        EXECUTE format('ALTER TABLE pm.%I ENABLE ROW LEVEL SECURITY', t);
        EXECUTE format('CREATE POLICY tenant_isolation ON pm.%I USING (tenant_id = (nullif(current_setting(''app.tenant_id'', true), ''''))::uuid)
            WITH CHECK (tenant_id = (nullif(current_setting(''app.tenant_id'', true), ''''))::uuid)', t);
    END LOOP;
END $$;

INSERT INTO pm.code_prefix (tenant_id, code, name, prefix, digits, created_by)
SELECT t.tenant_id, x.code, x.name, x.prefix, 3, '00000000-0000-7000-8000-000000000000'
FROM (SELECT DISTINCT tenant_id FROM pm.code_prefix) t
CROSS JOIN (VALUES ('work_location', 'Lokasi Kerja', 'MLP'), ('change_reason', 'Alasan Perubahan', 'MAL')) AS x(code, name, prefix)
WHERE NOT EXISTS (SELECT 1 FROM pm.code_prefix p WHERE p.tenant_id = t.tenant_id AND lower(p.code) = x.code);

DO $$ BEGIN
    IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'alir_pm_app') THEN
        GRANT SELECT, INSERT, UPDATE, DELETE ON pm.work_location, pm.work_location_building, pm.change_reason TO alir_pm_app;
    END IF;
END $$;
