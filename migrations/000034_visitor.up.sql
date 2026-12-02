-- Buku Tamu (ALIR_MVISIT_SERVICE keeps the visits): its masters live here.
--   Jenis Tamu (pm.visitor_type, menu pm.visitorType): the kinds of visitors and the rules each brings.
--   Tujuan Kunjungan (pm.visit_purpose, menu pm.visitPurpose): why people come, optionally for some kinds only.
--   Pos Penerimaan (pm.reception_post, menu pm.receptionPost): a lobby or guard post of a building, its hours and the
--     employees on duty there (their posts are where they may register and check visitors in and out).
--   Penerima Tamu Unit (pm.unit_receiver, menu pm.unitReceiver): who receives a visitor who asks for a unit rather than a
--     person, in order (the next one is told when the first does not answer).
-- Format Penomoran gets the scope "building" (token {GDG}: one counter per building).

CREATE TABLE pm.visitor_type (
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
    origin                  varchar(10)  NOT NULL DEFAULT 'external', -- external: no ALIR account; internal: an employee of another place
    color                   varchar(10)  NOT NULL DEFAULT 'blue',     -- badge and board colour
    check_identity          boolean      NOT NULL DEFAULT true,       -- the desk sees an identity document before check-in
    company_required        boolean      NOT NULL DEFAULT false,      -- the visitor's company or agency must be filled
    escort_required         boolean      NOT NULL DEFAULT false,      -- may not walk alone inside
    pass_days               smallint     NOT NULL DEFAULT 1,          -- days a pass lasts: 1 = the day of the visit
    CONSTRAINT visitor_type_pkey PRIMARY KEY (id),
    CONSTRAINT visitor_type_code_check CHECK (code ~ '^[A-Za-z0-9][A-Za-z0-9_-]*$'),
    CONSTRAINT visitor_type_name_check CHECK (btrim(name) <> ''),
    CONSTRAINT visitor_type_approval_level_check CHECK (approval_level_required IS NULL OR approval_level_required >= 1),
    CONSTRAINT visitor_type_validity_check CHECK (valid_from IS NULL OR valid_to IS NULL OR valid_to >= valid_from),
    CONSTRAINT visitor_type_delete_audit_check CHECK (is_deleted = (deleted_at IS NOT NULL) AND (NOT is_deleted OR deleted_by IS NOT NULL)),
    CONSTRAINT visitor_type_origin_check CHECK (origin IN ('external', 'internal')),
    CONSTRAINT visitor_type_color_check CHECK (color IN ('blue', 'green', 'orange', 'red', 'purple', 'teal', 'yellow', 'gray')),
    CONSTRAINT visitor_type_pass_days_check CHECK (pass_days BETWEEN 1 AND 31)
);
CREATE UNIQUE INDEX visitor_type_code_ci ON pm.visitor_type (tenant_id, lower(code));
CREATE UNIQUE INDEX visitor_type_name_live ON pm.visitor_type (tenant_id, lower(name)) WHERE NOT is_deleted;
CREATE INDEX idx_visitor_type_active ON pm.visitor_type (tenant_id, is_active, is_deleted);

CREATE TABLE pm.visit_purpose (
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
    CONSTRAINT visit_purpose_pkey PRIMARY KEY (id),
    CONSTRAINT visit_purpose_code_check CHECK (code ~ '^[A-Za-z0-9][A-Za-z0-9_-]*$'),
    CONSTRAINT visit_purpose_name_check CHECK (btrim(name) <> ''),
    CONSTRAINT visit_purpose_approval_level_check CHECK (approval_level_required IS NULL OR approval_level_required >= 1),
    CONSTRAINT visit_purpose_validity_check CHECK (valid_from IS NULL OR valid_to IS NULL OR valid_to >= valid_from),
    CONSTRAINT visit_purpose_delete_audit_check CHECK (is_deleted = (deleted_at IS NOT NULL) AND (NOT is_deleted OR deleted_by IS NOT NULL))
);
CREATE UNIQUE INDEX visit_purpose_code_ci ON pm.visit_purpose (tenant_id, lower(code));
CREATE UNIQUE INDEX visit_purpose_name_live ON pm.visit_purpose (tenant_id, lower(name)) WHERE NOT is_deleted;
CREATE INDEX idx_visit_purpose_active ON pm.visit_purpose (tenant_id, is_active, is_deleted);

-- The kinds of visitor a purpose is for (none: every kind).
CREATE TABLE pm.visit_purpose_type (
    tenant_id               uuid         NOT NULL DEFAULT (nullif(current_setting('app.tenant_id', true), ''))::uuid,
    visit_purpose_id        uuid         NOT NULL,
    visitor_type_id         uuid         NOT NULL,
    seq                     smallint     NOT NULL,
    CONSTRAINT visit_purpose_type_pkey PRIMARY KEY (visit_purpose_id, visitor_type_id),
    CONSTRAINT visit_purpose_type_purpose_fk FOREIGN KEY (visit_purpose_id) REFERENCES pm.visit_purpose (id) ON DELETE CASCADE,
    CONSTRAINT visit_purpose_type_type_fk FOREIGN KEY (visitor_type_id) REFERENCES pm.visitor_type (id)
);
CREATE INDEX idx_visit_purpose_type_type ON pm.visit_purpose_type (visitor_type_id);

CREATE TABLE pm.reception_post (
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
    building_id             uuid         NOT NULL,
    kind                    varchar(10)  NOT NULL DEFAULT 'lobby',  -- lobby (reception desk) | security (guard post) | other
    floor                   varchar(20)  NULL,
    open_time               time         NOT NULL DEFAULT '08:00',  -- on the building's clock
    close_time              time         NOT NULL DEFAULT '17:00',  -- the day's closing starts here
    group_headcount         boolean      NOT NULL DEFAULT false,    -- a group may be the leader plus a head count (names optional)
    CONSTRAINT reception_post_pkey PRIMARY KEY (id),
    CONSTRAINT reception_post_code_check CHECK (code ~ '^[A-Za-z0-9][A-Za-z0-9_-]*$'),
    CONSTRAINT reception_post_name_check CHECK (btrim(name) <> ''),
    CONSTRAINT reception_post_approval_level_check CHECK (approval_level_required IS NULL OR approval_level_required >= 1),
    CONSTRAINT reception_post_validity_check CHECK (valid_from IS NULL OR valid_to IS NULL OR valid_to >= valid_from),
    CONSTRAINT reception_post_delete_audit_check CHECK (is_deleted = (deleted_at IS NOT NULL) AND (NOT is_deleted OR deleted_by IS NOT NULL)),
    CONSTRAINT reception_post_kind_check CHECK (kind IN ('lobby', 'security', 'other')),
    CONSTRAINT reception_post_hours_check CHECK (close_time > open_time),
    CONSTRAINT reception_post_building_fk FOREIGN KEY (building_id) REFERENCES pm.building (id)
);
CREATE UNIQUE INDEX reception_post_code_ci ON pm.reception_post (tenant_id, lower(code));
CREATE UNIQUE INDEX reception_post_name_live ON pm.reception_post (tenant_id, building_id, lower(name)) WHERE NOT is_deleted;
CREATE INDEX idx_reception_post_building ON pm.reception_post (building_id);

-- The employees on duty at a post.
CREATE TABLE pm.reception_post_officer (
    tenant_id               uuid         NOT NULL DEFAULT (nullif(current_setting('app.tenant_id', true), ''))::uuid,
    reception_post_id       uuid         NOT NULL,
    employee_id             uuid         NOT NULL,
    seq                     smallint     NOT NULL,
    CONSTRAINT reception_post_officer_pkey PRIMARY KEY (reception_post_id, employee_id),
    CONSTRAINT reception_post_officer_post_fk FOREIGN KEY (reception_post_id) REFERENCES pm.reception_post (id) ON DELETE CASCADE,
    CONSTRAINT reception_post_officer_employee_fk FOREIGN KEY (employee_id) REFERENCES pm.employee (id)
);
CREATE INDEX idx_reception_post_officer_employee ON pm.reception_post_officer (employee_id);

CREATE TABLE pm.unit_receiver (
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
    CONSTRAINT unit_receiver_pkey PRIMARY KEY (id),
    CONSTRAINT unit_receiver_code_check CHECK (code ~ '^[A-Za-z0-9][A-Za-z0-9_-]*$'),
    CONSTRAINT unit_receiver_name_check CHECK (btrim(name) <> ''),
    CONSTRAINT unit_receiver_approval_level_check CHECK (approval_level_required IS NULL OR approval_level_required >= 1),
    CONSTRAINT unit_receiver_validity_check CHECK (valid_from IS NULL OR valid_to IS NULL OR valid_to >= valid_from),
    CONSTRAINT unit_receiver_delete_audit_check CHECK (is_deleted = (deleted_at IS NOT NULL) AND (NOT is_deleted OR deleted_by IS NOT NULL)),
    CONSTRAINT unit_receiver_unit_fk FOREIGN KEY (org_unit_id) REFERENCES pm.org_unit (id)
);
CREATE UNIQUE INDEX unit_receiver_code_ci ON pm.unit_receiver (tenant_id, lower(code));
CREATE UNIQUE INDEX unit_receiver_unit_live ON pm.unit_receiver (tenant_id, org_unit_id) WHERE NOT is_deleted;

-- The receivers of a unit, in the order they are told.
CREATE TABLE pm.unit_receiver_member (
    tenant_id               uuid         NOT NULL DEFAULT (nullif(current_setting('app.tenant_id', true), ''))::uuid,
    unit_receiver_id        uuid         NOT NULL,
    employee_id             uuid         NOT NULL,
    seq                     smallint     NOT NULL,
    CONSTRAINT unit_receiver_member_pkey PRIMARY KEY (unit_receiver_id, employee_id),
    CONSTRAINT unit_receiver_member_receiver_fk FOREIGN KEY (unit_receiver_id) REFERENCES pm.unit_receiver (id) ON DELETE CASCADE,
    CONSTRAINT unit_receiver_member_employee_fk FOREIGN KEY (employee_id) REFERENCES pm.employee (id)
);
CREATE INDEX idx_unit_receiver_member_employee ON pm.unit_receiver_member (employee_id);

DO $$
DECLARE t text;
BEGIN
    FOREACH t IN ARRAY ARRAY['visitor_type', 'visit_purpose', 'visit_purpose_type', 'reception_post', 'reception_post_officer', 'unit_receiver', 'unit_receiver_member'] LOOP
        EXECUTE format('ALTER TABLE pm.%I ENABLE ROW LEVEL SECURITY', t);
        EXECUTE format('CREATE POLICY tenant_isolation ON pm.%I USING (tenant_id = (nullif(current_setting(''app.tenant_id'', true), ''''))::uuid)
            WITH CHECK (tenant_id = (nullif(current_setting(''app.tenant_id'', true), ''''))::uuid)', t);
    END LOOP;
END $$;

INSERT INTO pm.code_prefix (tenant_id, code, name, prefix, digits, created_by)
SELECT t.tenant_id, x.code, x.name, x.prefix, 3, '00000000-0000-7000-8000-000000000000'
FROM (SELECT DISTINCT tenant_id FROM pm.code_prefix) t
CROSS JOIN (VALUES ('visitor_type', 'Jenis Tamu', 'MJT'), ('visit_purpose', 'Tujuan Kunjungan', 'MTU'),
                   ('reception_post', 'Pos Penerimaan', 'MPT'), ('unit_receiver', 'Penerima Tamu Unit', 'MPU')) AS x(code, name, prefix)
WHERE NOT EXISTS (SELECT 1 FROM pm.code_prefix p WHERE p.tenant_id = t.tenant_id AND lower(p.code) = x.code);

-- Format Penomoran: one counter per building ({GDG} = the building's code).
ALTER TABLE pm.doc_numbering DROP CONSTRAINT doc_numbering_scope_check;
ALTER TABLE pm.doc_numbering ADD CONSTRAINT doc_numbering_scope_check CHECK (scope IN ('global', 'company', 'unit', 'port', 'class', 'building'));

DO $$ BEGIN
    IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'alir_pm_app') THEN
        GRANT SELECT, INSERT, UPDATE, DELETE ON pm.visitor_type, pm.visit_purpose, pm.visit_purpose_type, pm.reception_post,
            pm.reception_post_officer, pm.unit_receiver, pm.unit_receiver_member TO alir_pm_app;
    END IF;
END $$;
