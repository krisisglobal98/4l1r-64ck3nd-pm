-- e-Arsip Tahap 2B, Serah Arsip: the modules that hand their final documents over to e-Arsip, and how each kind of
-- document they send is classified.
--   archive_source      Sumber Arsip: a module allowed to hand over (Persuratan, Freight Forwarding, HR, …), by the key
--                       it proves itself with at e-Arsip (ARCHIVE_SOURCE_KEYS), and the link back to its transaction.
--                       A module not registered (or inactive) for the company is refused.
--   archive_source_map  Peta Klasifikasi Sumber: per source and source document type (invoice, surat_keluar, …) the
--                       class its records get, a stricter security level if any, and whether e-Arsip declares them at
--                       once. A document type with no row waits in e-Arsip's Kotak Serah Terima for an archivist.
-- Both belong to a company (classes are the company's).

CREATE TABLE pm.archive_source (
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
    -- Archive Source Attributes
    source_key              varchar(30)  NOT NULL,           -- the module's key, e.g. ff, correspondence
    link_pattern            varchar(300) NULL,               -- back to the transaction: /ff/invoices/{ref} or http(s)://…{ref}
    CONSTRAINT archive_source_pkey PRIMARY KEY (id),
    CONSTRAINT archive_source_code_check CHECK (code ~ '^[A-Za-z0-9][A-Za-z0-9_-]*$'),
    CONSTRAINT archive_source_name_check CHECK (btrim(name) <> ''),
    CONSTRAINT archive_source_approval_level_check CHECK (approval_level_required IS NULL OR approval_level_required >= 1),
    CONSTRAINT archive_source_validity_check CHECK (valid_from IS NULL OR valid_to IS NULL OR valid_to >= valid_from),
    CONSTRAINT archive_source_delete_audit_check CHECK (is_deleted = (deleted_at IS NOT NULL) AND (NOT is_deleted OR deleted_by IS NOT NULL)),
    CONSTRAINT archive_source_key_check CHECK (source_key ~ '^[a-z][a-z0-9-]*$' AND source_key <> 'manual'),
    CONSTRAINT archive_source_link_check CHECK (link_pattern IS NULL OR (position('{ref}' IN link_pattern) > 0 AND link_pattern ~ '^(/|https?://)'))
);
CREATE UNIQUE INDEX archive_source_code_ci ON pm.archive_source (tenant_id, lower(code));
CREATE INDEX idx_archive_source_active ON pm.archive_source (tenant_id, is_active, is_deleted);
ALTER TABLE pm.archive_source ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON pm.archive_source USING (tenant_id = (nullif(current_setting('app.tenant_id', true), ''))::uuid)
    WITH CHECK (tenant_id = (nullif(current_setting('app.tenant_id', true), ''))::uuid);
CREATE UNIQUE INDEX archive_source_key_live ON pm.archive_source (tenant_id, source_key) WHERE NOT is_deleted;

CREATE TABLE pm.archive_source_map (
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
    -- Source Map Attributes (name = the document type as people call it, e.g. Invoice Penjualan)
    archive_source_id       uuid         NOT NULL,
    doc_type                varchar(40)  NOT NULL,           -- as the source sends it, e.g. invoice
    archive_class_id        uuid         NOT NULL,
    security_level_id       uuid         NULL,               -- stricter than the class's; null: the class's
    auto_declare            boolean      NOT NULL DEFAULT true,
    CONSTRAINT archive_source_map_pkey PRIMARY KEY (id),
    CONSTRAINT archive_source_map_code_check CHECK (code ~ '^[A-Za-z0-9][A-Za-z0-9_-]*$'),
    CONSTRAINT archive_source_map_name_check CHECK (btrim(name) <> ''),
    CONSTRAINT archive_source_map_approval_level_check CHECK (approval_level_required IS NULL OR approval_level_required >= 1),
    CONSTRAINT archive_source_map_validity_check CHECK (valid_from IS NULL OR valid_to IS NULL OR valid_to >= valid_from),
    CONSTRAINT archive_source_map_delete_audit_check CHECK (is_deleted = (deleted_at IS NOT NULL) AND (NOT is_deleted OR deleted_by IS NOT NULL)),
    CONSTRAINT archive_source_map_doc_type_check CHECK (doc_type ~ '^[a-z][a-z0-9_.-]*$'),
    CONSTRAINT archive_source_map_source_fk FOREIGN KEY (archive_source_id) REFERENCES pm.archive_source (id),
    CONSTRAINT archive_source_map_class_fk FOREIGN KEY (archive_class_id) REFERENCES pm.archive_class (id),
    CONSTRAINT archive_source_map_security_fk FOREIGN KEY (security_level_id) REFERENCES pm.security_level (id)
);
CREATE UNIQUE INDEX archive_source_map_code_ci ON pm.archive_source_map (tenant_id, lower(code));
CREATE INDEX idx_archive_source_map_active ON pm.archive_source_map (tenant_id, is_active, is_deleted);
ALTER TABLE pm.archive_source_map ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON pm.archive_source_map USING (tenant_id = (nullif(current_setting('app.tenant_id', true), ''))::uuid)
    WITH CHECK (tenant_id = (nullif(current_setting('app.tenant_id', true), ''))::uuid);
CREATE UNIQUE INDEX archive_source_map_type_live ON pm.archive_source_map (tenant_id, archive_source_id, doc_type) WHERE NOT is_deleted;
CREATE INDEX idx_archive_source_map_class ON pm.archive_source_map (archive_class_id);

INSERT INTO pm.code_prefix (tenant_id, code, name, prefix, digits, created_by)
SELECT t.tenant_id, x.code, x.name, x.prefix, x.digits, '00000000-0000-7000-8000-000000000000'
FROM (SELECT DISTINCT tenant_id FROM pm.code_prefix) t
CROSS JOIN (VALUES ('archive_source', 'Sumber Arsip', 'MSA', 3), ('archive_source_map', 'Peta Klasifikasi Sumber', 'MPA', 4)) AS x(code, name, prefix, digits)
WHERE NOT EXISTS (SELECT 1 FROM pm.code_prefix p WHERE p.tenant_id = t.tenant_id AND lower(p.code) = x.code);

DO $$ BEGIN
    IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'alir_pm_app') THEN
        GRANT SELECT, INSERT, UPDATE, DELETE ON pm.archive_source, pm.archive_source_map TO alir_pm_app;
    END IF;
END $$;
