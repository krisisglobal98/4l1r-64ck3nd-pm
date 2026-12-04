-- Employee Management, stage 5 (documents): the master Jenis Dokumen Karyawan (pm.employee_document_type, menu
-- pm.employeeDocumentType). Employee Management keeps each employee's documents (the files in the File service); this
-- master says, per kind of document:
--   category          identity | employment | decree | education | license | finance | exit | other
--   sensitive         class K4 (identity, tax, insurance, bank): seen only with Data Pribadi & Sensitif, every read logged
--   required          every employee must hold a valid one; narrowed to the listed Jenis Hubungan Kerja and/or Jabatan
--                     when either list is filled (an employee of a listed type OR holding a position of a listed jabatan)
--   number_required   the document's number must be recorded
--   has_expiry        it expires: its expiry date is recorded and reminded (30 and 7 days before)
--   multiple          an employee may hold several at once (certificates, decrees); otherwise a new one replaces the last
--   self_upload       employees upload it themselves (Employee Self Service); HR verifies it
--   retention         the Jadwal Retensi (e-Arsip) its files follow once handed over to the archive
CREATE TABLE pm.employee_document_type (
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
    category                varchar(12)  NOT NULL,
    sensitive               boolean      NOT NULL DEFAULT false,
    required                boolean      NOT NULL DEFAULT false,
    employment_type_codes   varchar(40)[] NOT NULL DEFAULT '{}',
    jabatan_codes           varchar(40)[] NOT NULL DEFAULT '{}',
    number_required         boolean      NOT NULL DEFAULT false,
    has_expiry              boolean      NOT NULL DEFAULT false,
    multiple                boolean      NOT NULL DEFAULT false,
    self_upload             boolean      NOT NULL DEFAULT false,
    retention_schedule_id   uuid         NULL,
    CONSTRAINT employee_document_type_pkey PRIMARY KEY (id),
    CONSTRAINT employee_document_type_code_check CHECK (code ~ '^[A-Za-z0-9][A-Za-z0-9_-]*$'),
    CONSTRAINT employee_document_type_name_check CHECK (btrim(name) <> ''),
    CONSTRAINT employee_document_type_approval_level_check CHECK (approval_level_required IS NULL OR approval_level_required >= 1),
    CONSTRAINT employee_document_type_validity_check CHECK (valid_from IS NULL OR valid_to IS NULL OR valid_to >= valid_from),
    CONSTRAINT employee_document_type_delete_audit_check CHECK (is_deleted = (deleted_at IS NOT NULL) AND (NOT is_deleted OR deleted_by IS NOT NULL)),
    CONSTRAINT employee_document_type_category_check CHECK (category IN ('identity', 'employment', 'decree', 'education', 'license', 'finance', 'exit', 'other')),
    CONSTRAINT employee_document_type_scope_check CHECK (required OR (cardinality(employment_type_codes) = 0 AND cardinality(jabatan_codes) = 0)),
    CONSTRAINT employee_document_type_retention_fk FOREIGN KEY (retention_schedule_id) REFERENCES pm.retention_schedule (id)
);
CREATE UNIQUE INDEX employee_document_type_code_ci ON pm.employee_document_type (tenant_id, lower(code));
CREATE UNIQUE INDEX employee_document_type_name_live ON pm.employee_document_type (tenant_id, lower(name)) WHERE NOT is_deleted;
CREATE INDEX idx_employee_document_type_active ON pm.employee_document_type (tenant_id, is_active, is_deleted);
CREATE INDEX idx_employee_document_type_retention ON pm.employee_document_type (retention_schedule_id);

ALTER TABLE pm.employee_document_type ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON pm.employee_document_type USING (tenant_id = (nullif(current_setting('app.tenant_id', true), ''))::uuid)
    WITH CHECK (tenant_id = (nullif(current_setting('app.tenant_id', true), ''))::uuid);

INSERT INTO pm.code_prefix (tenant_id, code, name, prefix, digits, created_by)
SELECT t.tenant_id, 'employee_document_type', 'Jenis Dokumen Karyawan', 'MDK', 3, '00000000-0000-7000-8000-000000000000'
FROM (SELECT DISTINCT tenant_id FROM pm.code_prefix) t
WHERE NOT EXISTS (SELECT 1 FROM pm.code_prefix p WHERE p.tenant_id = t.tenant_id AND lower(p.code) = 'employee_document_type');

DO $$ BEGIN
    IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'alir_pm_app') THEN
        GRANT SELECT, INSERT, UPDATE, DELETE ON pm.employee_document_type TO alir_pm_app;
    END IF;
END $$;
