-- Masters of e-Arsip (Corporate e-Archive; its records live in their own service later). Persuratan uses the security
-- levels and protection categories too.
--   retention_schedule   Jadwal Retensi Arsip (JRA): years active, years inactive, what happens at the end (destroy,
--                        keep permanently, review again), from what the count starts (document date, end of its year,
--                        or an event the source module reports: contract ended, employee left, …), and the legal basis.
--   security_level       Tingkat Kerahasiaan: Biasa, Terbatas, Rahasia, Sangat Rahasia (rank), and what a reader with
--                        access may do by default (download, print) and whether copies carry a watermark.
--   protection_category  Kategori Perlindungan: Personalia, Keuangan, Legal; only the holder roles (Auth role codes)
--                        open the content of records in it and approve access to them.
--   archive_class        Klasifikasi Arsip: the company's classification tree (fungsi → kegiatan → transaksi), each node
--                        with its classification code typed by the archivist (KU.03.01). Its schedule, security level,
--                        protection category and number format apply to it and to the nodes under it that set none.

CREATE TABLE pm.retention_schedule (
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
    -- Retention Schedule Attributes
    active_years            smallint     NOT NULL,           -- years with the owning unit (aktif)
    inactive_years          smallint     NOT NULL,           -- years with the records centre (inaktif)
    final_action            varchar(10)  NOT NULL,           -- destroy (musnah) | permanent | review (dinilai kembali)
    trigger_kind            varchar(15)  NOT NULL DEFAULT 'document_date', -- document_date | year_end | event
    trigger_event           varchar(30)  NULL,               -- trigger_kind = event: contract_end, employee_exit, …
    legal_basis             varchar(500) NULL,               -- the regulation or company policy it rests on
    CONSTRAINT retention_schedule_pkey PRIMARY KEY (id),
    CONSTRAINT retention_schedule_code_check CHECK (code ~ '^[A-Za-z0-9][A-Za-z0-9_-]*$'),
    CONSTRAINT retention_schedule_name_check CHECK (btrim(name) <> ''),
    CONSTRAINT retention_schedule_approval_level_check CHECK (approval_level_required IS NULL OR approval_level_required >= 1),
    CONSTRAINT retention_schedule_validity_check CHECK (valid_from IS NULL OR valid_to IS NULL OR valid_to >= valid_from),
    CONSTRAINT retention_schedule_delete_audit_check CHECK (is_deleted = (deleted_at IS NOT NULL) AND (NOT is_deleted OR deleted_by IS NOT NULL)),
    CONSTRAINT retention_schedule_years_check CHECK (active_years BETWEEN 0 AND 100 AND inactive_years BETWEEN 0 AND 100),
    CONSTRAINT retention_schedule_final_check CHECK (final_action IN ('destroy', 'permanent', 'review')),
    CONSTRAINT retention_schedule_trigger_check CHECK (trigger_kind IN ('document_date', 'year_end', 'event')
        AND (trigger_kind = 'event') = (trigger_event IS NOT NULL))
);
CREATE UNIQUE INDEX retention_schedule_code_ci ON pm.retention_schedule (tenant_id, lower(code));
CREATE INDEX idx_retention_schedule_active ON pm.retention_schedule (tenant_id, is_active, is_deleted);
ALTER TABLE pm.retention_schedule ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON pm.retention_schedule USING (tenant_id = (nullif(current_setting('app.tenant_id', true), ''))::uuid)
    WITH CHECK (tenant_id = (nullif(current_setting('app.tenant_id', true), ''))::uuid);

CREATE TABLE pm.security_level (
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
    -- Security Level Attributes
    rank                    smallint     NOT NULL,           -- 1 = most open
    allow_download          boolean      NOT NULL DEFAULT true,
    allow_print             boolean      NOT NULL DEFAULT true,
    watermark               boolean      NOT NULL DEFAULT false,
    CONSTRAINT security_level_pkey PRIMARY KEY (id),
    CONSTRAINT security_level_code_check CHECK (code ~ '^[A-Za-z0-9][A-Za-z0-9_-]*$'),
    CONSTRAINT security_level_name_check CHECK (btrim(name) <> ''),
    CONSTRAINT security_level_approval_level_check CHECK (approval_level_required IS NULL OR approval_level_required >= 1),
    CONSTRAINT security_level_validity_check CHECK (valid_from IS NULL OR valid_to IS NULL OR valid_to >= valid_from),
    CONSTRAINT security_level_delete_audit_check CHECK (is_deleted = (deleted_at IS NOT NULL) AND (NOT is_deleted OR deleted_by IS NOT NULL)),
    CONSTRAINT security_level_rank_check CHECK (rank BETWEEN 1 AND 9)
);
CREATE UNIQUE INDEX security_level_code_ci ON pm.security_level (tenant_id, lower(code));
CREATE INDEX idx_security_level_active ON pm.security_level (tenant_id, is_active, is_deleted);
ALTER TABLE pm.security_level ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON pm.security_level USING (tenant_id = (nullif(current_setting('app.tenant_id', true), ''))::uuid)
    WITH CHECK (tenant_id = (nullif(current_setting('app.tenant_id', true), ''))::uuid);
CREATE UNIQUE INDEX security_level_rank_live ON pm.security_level (tenant_id, rank) WHERE NOT is_deleted;

CREATE TABLE pm.protection_category (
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
    -- Protection Category Attributes
    holder_roles            varchar(40)[] NOT NULL DEFAULT '{}', -- Auth role codes; empty = Admin only
    CONSTRAINT protection_category_pkey PRIMARY KEY (id),
    CONSTRAINT protection_category_code_check CHECK (code ~ '^[A-Za-z0-9][A-Za-z0-9_-]*$'),
    CONSTRAINT protection_category_name_check CHECK (btrim(name) <> ''),
    CONSTRAINT protection_category_approval_level_check CHECK (approval_level_required IS NULL OR approval_level_required >= 1),
    CONSTRAINT protection_category_validity_check CHECK (valid_from IS NULL OR valid_to IS NULL OR valid_to >= valid_from),
    CONSTRAINT protection_category_delete_audit_check CHECK (is_deleted = (deleted_at IS NOT NULL) AND (NOT is_deleted OR deleted_by IS NOT NULL)),
    CONSTRAINT protection_category_roles_check CHECK (cardinality(holder_roles) <= 20)
);
CREATE UNIQUE INDEX protection_category_code_ci ON pm.protection_category (tenant_id, lower(code));
CREATE INDEX idx_protection_category_active ON pm.protection_category (tenant_id, is_active, is_deleted);
ALTER TABLE pm.protection_category ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON pm.protection_category USING (tenant_id = (nullif(current_setting('app.tenant_id', true), ''))::uuid)
    WITH CHECK (tenant_id = (nullif(current_setting('app.tenant_id', true), ''))::uuid);

CREATE TABLE pm.archive_class (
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
    -- Archive Class Attributes
    class_code              varchar(30)  NOT NULL,           -- typed by the archivist, e.g. KU.03.01
    parent_id               uuid         NULL,
    retention_schedule_id   uuid         NULL,               -- NULL: the parent's
    security_level_id       uuid         NULL,               -- NULL: the parent's
    protection_category_id  uuid         NULL,               -- NULL: the parent's (or none)
    numbering_doc_type      varchar(40)  NULL,               -- Format Penomoran document type; NULL: the parent's, at the top ARS
    vital                   boolean      NOT NULL DEFAULT false, -- records of the class are vital records by default
    CONSTRAINT archive_class_pkey PRIMARY KEY (id),
    CONSTRAINT archive_class_code_check CHECK (code ~ '^[A-Za-z0-9][A-Za-z0-9_-]*$'),
    CONSTRAINT archive_class_name_check CHECK (btrim(name) <> ''),
    CONSTRAINT archive_class_approval_level_check CHECK (approval_level_required IS NULL OR approval_level_required >= 1),
    CONSTRAINT archive_class_validity_check CHECK (valid_from IS NULL OR valid_to IS NULL OR valid_to >= valid_from),
    CONSTRAINT archive_class_delete_audit_check CHECK (is_deleted = (deleted_at IS NOT NULL) AND (NOT is_deleted OR deleted_by IS NOT NULL)),
    CONSTRAINT archive_class_class_code_check CHECK (class_code ~ '^[A-Za-z0-9][A-Za-z0-9./-]*$'),
    CONSTRAINT archive_class_parent_fk FOREIGN KEY (parent_id) REFERENCES pm.archive_class (id),
    CONSTRAINT archive_class_parent_self_check CHECK (parent_id IS NULL OR parent_id <> id),
    CONSTRAINT archive_class_retention_fk FOREIGN KEY (retention_schedule_id) REFERENCES pm.retention_schedule (id),
    CONSTRAINT archive_class_security_fk FOREIGN KEY (security_level_id) REFERENCES pm.security_level (id),
    CONSTRAINT archive_class_protection_fk FOREIGN KEY (protection_category_id) REFERENCES pm.protection_category (id)
);
CREATE UNIQUE INDEX archive_class_code_ci ON pm.archive_class (tenant_id, lower(code));
CREATE INDEX idx_archive_class_active ON pm.archive_class (tenant_id, is_active, is_deleted);
ALTER TABLE pm.archive_class ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON pm.archive_class USING (tenant_id = (nullif(current_setting('app.tenant_id', true), ''))::uuid)
    WITH CHECK (tenant_id = (nullif(current_setting('app.tenant_id', true), ''))::uuid);
CREATE UNIQUE INDEX archive_class_class_code_live ON pm.archive_class (tenant_id, lower(class_code)) WHERE NOT is_deleted;
CREATE INDEX idx_archive_class_parent ON pm.archive_class (parent_id);

-- Archive numbers may count per classification: {KLAS} is the class code in the number.
ALTER TABLE pm.doc_numbering DROP CONSTRAINT doc_numbering_scope_check;
ALTER TABLE pm.doc_numbering ADD CONSTRAINT doc_numbering_scope_check CHECK (scope IN ('global', 'company', 'unit', 'port', 'class'));

-- ---------------------------------------------------------------- Generated codes of every existing tenant
-- (the default security levels, protection categories and the ARS number format are added when a tenant is prepared,
-- see internal/platform/tenant)
INSERT INTO pm.code_prefix (tenant_id, code, name, prefix, digits, created_by)
SELECT t.tenant_id, x.code, x.name, x.prefix, x.digits, '00000000-0000-7000-8000-000000000000'
FROM (SELECT DISTINCT tenant_id FROM pm.code_prefix) t
CROSS JOIN (VALUES ('retention_schedule', 'Jadwal Retensi', 'MJR', 3), ('security_level', 'Tingkat Kerahasiaan', 'MTK', 3),
                   ('protection_category', 'Kategori Perlindungan', 'MKP', 3), ('archive_class', 'Klasifikasi Arsip', 'MKA', 4)) AS x(code, name, prefix, digits)
WHERE NOT EXISTS (SELECT 1 FROM pm.code_prefix p WHERE p.tenant_id = t.tenant_id AND lower(p.code) = x.code);

DO $$ BEGIN
    IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'alir_pm_app') THEN
        GRANT SELECT, INSERT, UPDATE, DELETE ON pm.retention_schedule, pm.security_level, pm.protection_category, pm.archive_class TO alir_pm_app;
    END IF;
END $$;
