-- Phone Extension (direktori komunikasi): its masters live here; favourites, correction reports and verification rounds
-- live in ALIR_PHONE_SERVICE.
--   Sistem Telepon (pm.phone_system, menu pm.phoneSystem): one telephone system (PBX) of the company, the number callers
--     from outside dial first, how long its extension numbers are, the buildings it serves and who keeps its extensions.
--     Every company has one default system that serves every building not listed in another.
--   Nomor Ekstensi (pm.phone_extension, menu pm.phoneExtension): one extension (a desk phone or a line) at a place, its
--     status and whom it reaches: employees, a unit, a Kontak Layanan, a meeting room or a reception post. Unique per
--     system; a number given up waits PHONE_REUSE_COOLDOWN_DAYS before another extension may take it.
--   Kontak Layanan (pm.service_contact, menu pm.serviceContact): a function reached whoever is on duty (helpdesk,
--     security, clinic, emergency), for one building or all, optionally with a number outside the PBX (118, 113).
--   Pengecualian Direktori (pm.directory_exception, menu pm.directoryException): an employee hidden from the directory,
--     or reached through another extension (a director through the secretary), with the reason.
--   Alias Unit (pm.unit_alias, menu pm.unitAlias): other words people search a unit by (HRD, AP, TI).
-- pm.phone_extension_event keeps every change of an extension (append-only).

CREATE TABLE pm.phone_system (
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
    is_default              boolean      NOT NULL DEFAULT false,  -- serves every building no other system lists
    main_number             varchar(30)  NULL,                    -- dialled from outside before the extension
    ext_min_length          smallint     NOT NULL DEFAULT 3,
    ext_max_length          smallint     NOT NULL DEFAULT 5,
    CONSTRAINT phone_system_pkey PRIMARY KEY (id),
    CONSTRAINT phone_system_code_check CHECK (code ~ '^[A-Za-z0-9][A-Za-z0-9_-]*$'),
    CONSTRAINT phone_system_name_check CHECK (btrim(name) <> ''),
    CONSTRAINT phone_system_approval_level_check CHECK (approval_level_required IS NULL OR approval_level_required >= 1),
    CONSTRAINT phone_system_validity_check CHECK (valid_from IS NULL OR valid_to IS NULL OR valid_to >= valid_from),
    CONSTRAINT phone_system_delete_audit_check CHECK (is_deleted = (deleted_at IS NOT NULL) AND (NOT is_deleted OR deleted_by IS NOT NULL)),
    CONSTRAINT phone_system_length_check CHECK (ext_min_length BETWEEN 1 AND 8 AND ext_max_length BETWEEN ext_min_length AND 8)
);
CREATE UNIQUE INDEX phone_system_code_ci ON pm.phone_system (tenant_id, lower(code));
CREATE UNIQUE INDEX phone_system_name_live ON pm.phone_system (tenant_id, lower(name)) WHERE NOT is_deleted;
CREATE UNIQUE INDEX phone_system_default_live ON pm.phone_system (tenant_id) WHERE is_default AND NOT is_deleted;

-- The buildings a system serves: a building belongs to one system.
CREATE TABLE pm.phone_system_building (
    tenant_id               uuid         NOT NULL DEFAULT (nullif(current_setting('app.tenant_id', true), ''))::uuid,
    phone_system_id         uuid         NOT NULL,
    building_id             uuid         NOT NULL,
    seq                     smallint     NOT NULL,
    CONSTRAINT phone_system_building_pkey PRIMARY KEY (phone_system_id, building_id),
    CONSTRAINT phone_system_building_system_fk FOREIGN KEY (phone_system_id) REFERENCES pm.phone_system (id) ON DELETE CASCADE,
    CONSTRAINT phone_system_building_building_fk FOREIGN KEY (building_id) REFERENCES pm.building (id)
);
CREATE UNIQUE INDEX phone_system_building_one ON pm.phone_system_building (tenant_id, building_id);

-- Who keeps the extensions of a system: of one of its buildings, or of all of them (building NULL).
CREATE TABLE pm.phone_system_admin (
    tenant_id               uuid         NOT NULL DEFAULT (nullif(current_setting('app.tenant_id', true), ''))::uuid,
    phone_system_id         uuid         NOT NULL,
    seq                     smallint     NOT NULL,
    employee_id             uuid         NOT NULL,
    building_id             uuid         NULL,
    CONSTRAINT phone_system_admin_pkey PRIMARY KEY (phone_system_id, seq),
    CONSTRAINT phone_system_admin_system_fk FOREIGN KEY (phone_system_id) REFERENCES pm.phone_system (id) ON DELETE CASCADE,
    CONSTRAINT phone_system_admin_employee_fk FOREIGN KEY (employee_id) REFERENCES pm.employee (id),
    CONSTRAINT phone_system_admin_building_fk FOREIGN KEY (building_id) REFERENCES pm.building (id)
);
CREATE INDEX idx_phone_system_admin_employee ON pm.phone_system_admin (employee_id);

CREATE TABLE pm.service_contact (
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
    category                varchar(12)  NOT NULL DEFAULT 'general',
    building_id             uuid         NULL,                    -- NULL: every building
    is_emergency            boolean      NOT NULL DEFAULT false,  -- pinned first, on the emergency list
    external_number         varchar(30)  NULL,                    -- a number outside the PBX (118, 113, a hospital)
    aliases                 varchar(300) NULL,                    -- other words to search it by, comma separated
    CONSTRAINT service_contact_pkey PRIMARY KEY (id),
    CONSTRAINT service_contact_code_check CHECK (code ~ '^[A-Za-z0-9][A-Za-z0-9_-]*$'),
    CONSTRAINT service_contact_name_check CHECK (btrim(name) <> ''),
    CONSTRAINT service_contact_approval_level_check CHECK (approval_level_required IS NULL OR approval_level_required >= 1),
    CONSTRAINT service_contact_validity_check CHECK (valid_from IS NULL OR valid_to IS NULL OR valid_to >= valid_from),
    CONSTRAINT service_contact_delete_audit_check CHECK (is_deleted = (deleted_at IS NOT NULL) AND (NOT is_deleted OR deleted_by IS NOT NULL)),
    CONSTRAINT service_contact_category_check CHECK (category IN ('helpdesk', 'security', 'health', 'emergency', 'facility', 'general')),
    CONSTRAINT service_contact_building_fk FOREIGN KEY (building_id) REFERENCES pm.building (id)
);
CREATE UNIQUE INDEX service_contact_code_ci ON pm.service_contact (tenant_id, lower(code));
CREATE UNIQUE INDEX service_contact_name_live ON pm.service_contact (tenant_id, coalesce(building_id, '00000000-0000-0000-0000-000000000000'::uuid), lower(name)) WHERE NOT is_deleted;
CREATE INDEX idx_service_contact_building ON pm.service_contact (building_id);

CREATE TABLE pm.phone_extension (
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
    number                  varchar(8)   NOT NULL,
    building_id             uuid         NOT NULL,
    floor                   varchar(20)  NULL,
    room                    varchar(60)  NULL,
    line_status             varchar(8)   NOT NULL DEFAULT 'active',  -- active | spare (installed, unused) | inactive
    status_since            date         NOT NULL DEFAULT current_date, -- when line_status last changed (reuse waits from here)
    shared                  boolean      NOT NULL DEFAULT false,     -- reaches several people, or a person and a unit
    org_unit_id             uuid         NULL,
    service_contact_id      uuid         NULL,
    meeting_room_id         uuid         NULL,
    reception_post_id       uuid         NULL,
    CONSTRAINT phone_extension_pkey PRIMARY KEY (id),
    CONSTRAINT phone_extension_code_check CHECK (code ~ '^[A-Za-z0-9][A-Za-z0-9_-]*$'),
    CONSTRAINT phone_extension_name_check CHECK (btrim(name) <> ''),
    CONSTRAINT phone_extension_approval_level_check CHECK (approval_level_required IS NULL OR approval_level_required >= 1),
    CONSTRAINT phone_extension_validity_check CHECK (valid_from IS NULL OR valid_to IS NULL OR valid_to >= valid_from),
    CONSTRAINT phone_extension_delete_audit_check CHECK (is_deleted = (deleted_at IS NOT NULL) AND (NOT is_deleted OR deleted_by IS NOT NULL)),
    CONSTRAINT phone_extension_number_check CHECK (number ~ '^[0-9]{1,8}$'),
    CONSTRAINT phone_extension_line_status_check CHECK (line_status IN ('active', 'spare', 'inactive')),
    CONSTRAINT phone_extension_idle_check CHECK (line_status = 'active' OR (org_unit_id IS NULL AND service_contact_id IS NULL AND meeting_room_id IS NULL AND reception_post_id IS NULL)),
    CONSTRAINT phone_extension_building_fk FOREIGN KEY (building_id) REFERENCES pm.building (id),
    CONSTRAINT phone_extension_unit_fk FOREIGN KEY (org_unit_id) REFERENCES pm.org_unit (id),
    CONSTRAINT phone_extension_service_fk FOREIGN KEY (service_contact_id) REFERENCES pm.service_contact (id),
    CONSTRAINT phone_extension_room_fk FOREIGN KEY (meeting_room_id) REFERENCES pm.meeting_room (id),
    CONSTRAINT phone_extension_post_fk FOREIGN KEY (reception_post_id) REFERENCES pm.reception_post (id)
);
CREATE UNIQUE INDEX phone_extension_code_ci ON pm.phone_extension (tenant_id, lower(code));
CREATE INDEX idx_phone_extension_number ON pm.phone_extension (tenant_id, number);
CREATE INDEX idx_phone_extension_building ON pm.phone_extension (building_id);
CREATE INDEX idx_phone_extension_unit ON pm.phone_extension (org_unit_id) WHERE org_unit_id IS NOT NULL;
CREATE INDEX idx_phone_extension_service ON pm.phone_extension (service_contact_id) WHERE service_contact_id IS NOT NULL;
CREATE INDEX idx_phone_extension_room ON pm.phone_extension (meeting_room_id) WHERE meeting_room_id IS NOT NULL;
CREATE INDEX idx_phone_extension_post ON pm.phone_extension (reception_post_id) WHERE reception_post_id IS NOT NULL;

-- The employees an extension reaches; is_primary: the extension the directory shows first for that person.
CREATE TABLE pm.phone_extension_holder (
    tenant_id               uuid         NOT NULL DEFAULT (nullif(current_setting('app.tenant_id', true), ''))::uuid,
    phone_extension_id      uuid         NOT NULL,
    employee_id             uuid         NOT NULL,
    seq                     smallint     NOT NULL,
    is_primary              boolean      NOT NULL DEFAULT false,
    CONSTRAINT phone_extension_holder_pkey PRIMARY KEY (phone_extension_id, employee_id),
    CONSTRAINT phone_extension_holder_extension_fk FOREIGN KEY (phone_extension_id) REFERENCES pm.phone_extension (id) ON DELETE CASCADE,
    CONSTRAINT phone_extension_holder_employee_fk FOREIGN KEY (employee_id) REFERENCES pm.employee (id)
);
CREATE INDEX idx_phone_extension_holder_employee ON pm.phone_extension_holder (employee_id);

-- Every change of an extension, never updated or deleted: who, when, what changed (field → [before, after]), why, and
-- where it came from (manual, excel, report, pbx).
CREATE TABLE pm.phone_extension_event (
    id                      uuid         NOT NULL DEFAULT pm.uuid_v7(),
    tenant_id               uuid         NOT NULL DEFAULT (nullif(current_setting('app.tenant_id', true), ''))::uuid,
    phone_extension_id      uuid         NOT NULL,
    at                      timestamptz  NOT NULL DEFAULT clock_timestamp(),
    actor_id                uuid         NOT NULL,
    kind                    varchar(10)  NOT NULL,
    source                  varchar(10)  NOT NULL DEFAULT 'manual',
    changes                 jsonb        NOT NULL DEFAULT '{}',
    reason                  varchar(500) NULL,
    CONSTRAINT phone_extension_event_pkey PRIMARY KEY (id),
    CONSTRAINT phone_extension_event_extension_fk FOREIGN KEY (phone_extension_id) REFERENCES pm.phone_extension (id),
    CONSTRAINT phone_extension_event_kind_check CHECK (kind IN ('created', 'updated', 'deleted')),
    CONSTRAINT phone_extension_event_source_check CHECK (source IN ('manual', 'excel', 'report', 'pbx'))
);
CREATE INDEX idx_phone_extension_event_extension ON pm.phone_extension_event (phone_extension_id, at);

CREATE TABLE pm.directory_exception (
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
    employee_id             uuid         NOT NULL,
    mode                    varchar(6)   NOT NULL,                -- hidden | via
    via_extension_id        uuid         NULL,                    -- mode via: the extension callers are sent to
    reason                  varchar(500) NOT NULL,
    CONSTRAINT directory_exception_pkey PRIMARY KEY (id),
    CONSTRAINT directory_exception_code_check CHECK (code ~ '^[A-Za-z0-9][A-Za-z0-9_-]*$'),
    CONSTRAINT directory_exception_name_check CHECK (btrim(name) <> ''),
    CONSTRAINT directory_exception_approval_level_check CHECK (approval_level_required IS NULL OR approval_level_required >= 1),
    CONSTRAINT directory_exception_validity_check CHECK (valid_from IS NULL OR valid_to IS NULL OR valid_to >= valid_from),
    CONSTRAINT directory_exception_delete_audit_check CHECK (is_deleted = (deleted_at IS NOT NULL) AND (NOT is_deleted OR deleted_by IS NOT NULL)),
    CONSTRAINT directory_exception_mode_check CHECK (mode IN ('hidden', 'via') AND (mode = 'via') = (via_extension_id IS NOT NULL)),
    CONSTRAINT directory_exception_reason_check CHECK (btrim(reason) <> ''),
    CONSTRAINT directory_exception_employee_fk FOREIGN KEY (employee_id) REFERENCES pm.employee (id),
    CONSTRAINT directory_exception_via_fk FOREIGN KEY (via_extension_id) REFERENCES pm.phone_extension (id)
);
CREATE UNIQUE INDEX directory_exception_code_ci ON pm.directory_exception (tenant_id, lower(code));
CREATE UNIQUE INDEX directory_exception_employee_live ON pm.directory_exception (tenant_id, employee_id) WHERE NOT is_deleted;
CREATE INDEX idx_directory_exception_via ON pm.directory_exception (via_extension_id) WHERE via_extension_id IS NOT NULL;

CREATE TABLE pm.unit_alias (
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
    org_unit_id             uuid         NOT NULL,
    aliases                 varchar(300) NOT NULL,                -- comma separated
    CONSTRAINT unit_alias_pkey PRIMARY KEY (id),
    CONSTRAINT unit_alias_code_check CHECK (code ~ '^[A-Za-z0-9][A-Za-z0-9_-]*$'),
    CONSTRAINT unit_alias_name_check CHECK (btrim(name) <> ''),
    CONSTRAINT unit_alias_approval_level_check CHECK (approval_level_required IS NULL OR approval_level_required >= 1),
    CONSTRAINT unit_alias_validity_check CHECK (valid_from IS NULL OR valid_to IS NULL OR valid_to >= valid_from),
    CONSTRAINT unit_alias_delete_audit_check CHECK (is_deleted = (deleted_at IS NOT NULL) AND (NOT is_deleted OR deleted_by IS NOT NULL)),
    CONSTRAINT unit_alias_aliases_check CHECK (btrim(aliases) <> ''),
    CONSTRAINT unit_alias_unit_fk FOREIGN KEY (org_unit_id) REFERENCES pm.org_unit (id)
);
CREATE UNIQUE INDEX unit_alias_code_ci ON pm.unit_alias (tenant_id, lower(code));
CREATE UNIQUE INDEX unit_alias_unit_live ON pm.unit_alias (tenant_id, org_unit_id) WHERE NOT is_deleted;

DO $$
DECLARE t text;
BEGIN
    FOREACH t IN ARRAY ARRAY['phone_system', 'phone_system_building', 'phone_system_admin', 'service_contact', 'phone_extension',
                             'phone_extension_holder', 'phone_extension_event', 'directory_exception', 'unit_alias'] LOOP
        EXECUTE format('ALTER TABLE pm.%I ENABLE ROW LEVEL SECURITY', t);
        EXECUTE format('CREATE POLICY tenant_isolation ON pm.%I USING (tenant_id = (nullif(current_setting(''app.tenant_id'', true), ''''))::uuid)
            WITH CHECK (tenant_id = (nullif(current_setting(''app.tenant_id'', true), ''''))::uuid)', t);
    END LOOP;
END $$;

INSERT INTO pm.code_prefix (tenant_id, code, name, prefix, digits, created_by)
SELECT t.tenant_id, x.code, x.name, x.prefix, x.digits, '00000000-0000-7000-8000-000000000000'
FROM (SELECT DISTINCT tenant_id FROM pm.code_prefix) t
CROSS JOIN (VALUES ('phone_system', 'Sistem Telepon', 'MTL', 3), ('phone_extension', 'Nomor Ekstensi', 'MNE', 4),
                   ('service_contact', 'Kontak Layanan', 'MKL', 3), ('directory_exception', 'Pengecualian Direktori', 'MPD', 3),
                   ('unit_alias', 'Alias Unit', 'MAU', 3)) AS x(code, name, prefix, digits)
WHERE NOT EXISTS (SELECT 1 FROM pm.code_prefix p WHERE p.tenant_id = t.tenant_id AND lower(p.code) = x.code);

DO $$ BEGIN
    IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'alir_pm_app') THEN
        GRANT SELECT, INSERT, UPDATE, DELETE ON pm.phone_system, pm.phone_system_building, pm.phone_system_admin, pm.service_contact,
            pm.phone_extension, pm.phone_extension_holder, pm.directory_exception, pm.unit_alias TO alir_pm_app;
        GRANT SELECT, INSERT ON pm.phone_extension_event TO alir_pm_app;
    END IF;
END $$;
