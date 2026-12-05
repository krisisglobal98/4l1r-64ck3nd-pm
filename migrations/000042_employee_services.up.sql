-- Employee Self Service, Tahap 0 (concept 2026-12-04, decisions S4 and S19): the masters Jenis Layanan Karyawan
-- (pm.employee_service_type, menu pm.employeeServiceType, prefix MLY) and Tim Layanan Karyawan
-- (pm.employee_service_team, menu pm.employeeServiceTeam, prefix MTY). The requests themselves are kept by
-- ALIR_ESS_SERVICE.
--
-- employee_service_type, per entry of the catalog:
--   category          letter | document | data | question | request | other (how the catalog groups it)
--   owner             hr = Layanan HR, handled by the ESS service; any other value is the module whose page link_path opens
--   feed_kind         the kind of status the owner module sends to Pengajuan Saya (e.g. em.request): sla_days applies to it
--   employment_type_codes / work_location_codes   who may ask (empty = everyone)
--   approval          none (HR verifies) | supervisor (the supervisor's opinion first) | manager (HR Manager approves)
--   sla_days          target in working days (paused while HR waits for the employee)
--   sensitive         only officers with menu em.serviceSensitive open the content
--   result_kind       letter | document | answer | action; a letter takes its number from numbering_doc_type
--   fields            the form ([{key, label, type, required, choices}])
--   letter_template   the letter's text with placeholders ({nama}, {isian:<key>}, …)
--   required_doc_type_codes   Jenis Dokumen Karyawan HR checks with the request (no new upload when on file)
--   on_behalf         HR or a unit administrator may file it for an employee
--   email_notify      the employee is also told by email (central Notification module)
CREATE TABLE pm.employee_service_type (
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
    category                varchar(12)   NOT NULL,
    owner                   varchar(30)   NOT NULL DEFAULT 'hr',
    link_path               varchar(200)  NULL,
    feed_kind               varchar(60)   NULL,
    employment_type_codes   varchar(40)[] NOT NULL DEFAULT '{}',
    work_location_codes     varchar(40)[] NOT NULL DEFAULT '{}',
    approval                varchar(12)   NOT NULL DEFAULT 'none',
    sla_days                integer       NOT NULL DEFAULT 3,
    sensitive               boolean       NOT NULL DEFAULT false,
    result_kind             varchar(12)   NOT NULL DEFAULT 'answer',
    fields                  jsonb         NOT NULL DEFAULT '[]',
    numbering_doc_type      varchar(40)   NULL,
    letter_template         text          NULL,
    required_doc_type_codes varchar(40)[] NOT NULL DEFAULT '{}',
    on_behalf               boolean       NOT NULL DEFAULT true,
    email_notify            boolean       NOT NULL DEFAULT true,
    CONSTRAINT employee_service_type_pkey PRIMARY KEY (id),
    CONSTRAINT employee_service_type_code_check CHECK (code ~ '^[A-Za-z0-9][A-Za-z0-9_-]*$'),
    CONSTRAINT employee_service_type_name_check CHECK (btrim(name) <> ''),
    CONSTRAINT employee_service_type_approval_level_check CHECK (approval_level_required IS NULL OR approval_level_required >= 1),
    CONSTRAINT employee_service_type_validity_check CHECK (valid_from IS NULL OR valid_to IS NULL OR valid_to >= valid_from),
    CONSTRAINT employee_service_type_delete_audit_check CHECK (is_deleted = (deleted_at IS NOT NULL) AND (NOT is_deleted OR deleted_by IS NOT NULL)),
    CONSTRAINT employee_service_type_category_check CHECK (category IN ('letter', 'document', 'data', 'question', 'request', 'other')),
    CONSTRAINT employee_service_type_owner_check CHECK (owner ~ '^[a-z][a-z0-9-]*$'),
    CONSTRAINT employee_service_type_link_check CHECK ((owner = 'hr') = (link_path IS NULL)),
    CONSTRAINT employee_service_type_approval_check CHECK (approval IN ('none', 'supervisor', 'manager') AND (owner = 'hr' OR approval = 'none')),
    CONSTRAINT employee_service_type_sla_check CHECK (sla_days BETWEEN 1 AND 60),
    CONSTRAINT employee_service_type_result_check CHECK (result_kind IN ('letter', 'document', 'answer', 'action')),
    CONSTRAINT employee_service_type_letter_check CHECK ((result_kind = 'letter') = (numbering_doc_type IS NOT NULL) AND (result_kind = 'letter' OR letter_template IS NULL)),
    CONSTRAINT employee_service_type_fields_check CHECK (jsonb_typeof(fields) = 'array')
);
CREATE UNIQUE INDEX employee_service_type_code_ci ON pm.employee_service_type (tenant_id, lower(code));
CREATE UNIQUE INDEX employee_service_type_name_live ON pm.employee_service_type (tenant_id, lower(name)) WHERE NOT is_deleted;
CREATE INDEX idx_employee_service_type_active ON pm.employee_service_type (tenant_id, is_active, is_deleted);

ALTER TABLE pm.employee_service_type ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON pm.employee_service_type USING (tenant_id = (nullif(current_setting('app.tenant_id', true), ''))::uuid)
    WITH CHECK (tenant_id = (nullif(current_setting('app.tenant_id', true), ''))::uuid);

-- employee_service_team: the work locations a team serves (one team per location), the central team (one per
-- company, for every location without a team) and its members (Karyawan codes).
CREATE TABLE pm.employee_service_team (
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
    work_location_codes     varchar(40)[] NOT NULL DEFAULT '{}',
    central                 boolean       NOT NULL DEFAULT false,
    member_codes            varchar(40)[] NOT NULL DEFAULT '{}',
    CONSTRAINT employee_service_team_pkey PRIMARY KEY (id),
    CONSTRAINT employee_service_team_code_check CHECK (code ~ '^[A-Za-z0-9][A-Za-z0-9_-]*$'),
    CONSTRAINT employee_service_team_name_check CHECK (btrim(name) <> ''),
    CONSTRAINT employee_service_team_approval_level_check CHECK (approval_level_required IS NULL OR approval_level_required >= 1),
    CONSTRAINT employee_service_team_validity_check CHECK (valid_from IS NULL OR valid_to IS NULL OR valid_to >= valid_from),
    CONSTRAINT employee_service_team_delete_audit_check CHECK (is_deleted = (deleted_at IS NOT NULL) AND (NOT is_deleted OR deleted_by IS NOT NULL)),
    CONSTRAINT employee_service_team_scope_check CHECK (central OR cardinality(work_location_codes) > 0)
);
CREATE UNIQUE INDEX employee_service_team_code_ci ON pm.employee_service_team (tenant_id, lower(code));
CREATE UNIQUE INDEX employee_service_team_name_live ON pm.employee_service_team (tenant_id, lower(name)) WHERE NOT is_deleted;
CREATE UNIQUE INDEX employee_service_team_central ON pm.employee_service_team (tenant_id) WHERE central AND NOT is_deleted;
CREATE INDEX idx_employee_service_team_active ON pm.employee_service_team (tenant_id, is_active, is_deleted);

ALTER TABLE pm.employee_service_team ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON pm.employee_service_team USING (tenant_id = (nullif(current_setting('app.tenant_id', true), ''))::uuid)
    WITH CHECK (tenant_id = (nullif(current_setting('app.tenant_id', true), ''))::uuid);

INSERT INTO pm.code_prefix (tenant_id, code, name, prefix, digits, created_by)
SELECT t.tenant_id, x.code, x.name, x.prefix, 3, '00000000-0000-7000-8000-000000000000'
FROM (SELECT DISTINCT tenant_id FROM pm.code_prefix) t
CROSS JOIN (VALUES ('employee_service_type', 'Jenis Layanan Karyawan', 'MLY'), ('employee_service_team', 'Tim Layanan Karyawan', 'MTY')) x (code, name, prefix)
WHERE NOT EXISTS (SELECT 1 FROM pm.code_prefix p WHERE p.tenant_id = t.tenant_id AND lower(p.code) = x.code);

DO $$ BEGIN
    IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'alir_pm_app') THEN
        GRANT SELECT, INSERT, UPDATE, DELETE ON pm.employee_service_type, pm.employee_service_team TO alir_pm_app;
    END IF;
END $$;
