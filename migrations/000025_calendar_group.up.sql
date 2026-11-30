-- Grup Kalender (Kalender Perusahaan, menu pm.calendarGroup): a team across departments and units — a project team, a
-- committee — whose members are employees. Events published to a group are seen by its members (the calendar service
-- reads the groups of the caller from GET /pm/org/me).

CREATE TABLE pm.calendar_group (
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
    CONSTRAINT calendar_group_pkey PRIMARY KEY (id),
    CONSTRAINT calendar_group_code_check CHECK (code ~ '^[A-Za-z0-9][A-Za-z0-9_-]*$'),
    CONSTRAINT calendar_group_name_check CHECK (btrim(name) <> ''),
    CONSTRAINT calendar_group_approval_level_check CHECK (approval_level_required IS NULL OR approval_level_required >= 1),
    CONSTRAINT calendar_group_validity_check CHECK (valid_from IS NULL OR valid_to IS NULL OR valid_to >= valid_from),
    CONSTRAINT calendar_group_delete_audit_check CHECK (is_deleted = (deleted_at IS NOT NULL) AND (NOT is_deleted OR deleted_by IS NOT NULL))
);
CREATE UNIQUE INDEX calendar_group_code_ci ON pm.calendar_group (tenant_id, lower(code));
CREATE UNIQUE INDEX calendar_group_name_live ON pm.calendar_group (tenant_id, lower(name)) WHERE NOT is_deleted;
CREATE INDEX idx_calendar_group_active ON pm.calendar_group (tenant_id, is_active, is_deleted);
ALTER TABLE pm.calendar_group ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON pm.calendar_group USING (tenant_id = (nullif(current_setting('app.tenant_id', true), ''))::uuid)
    WITH CHECK (tenant_id = (nullif(current_setting('app.tenant_id', true), ''))::uuid);

CREATE TABLE pm.calendar_group_member (
    tenant_id               uuid         NOT NULL DEFAULT (nullif(current_setting('app.tenant_id', true), ''))::uuid,
    calendar_group_id       uuid         NOT NULL,
    employee_id             uuid         NOT NULL,
    seq                     smallint     NOT NULL,           -- order on the form, from 1
    CONSTRAINT calendar_group_member_pkey PRIMARY KEY (calendar_group_id, employee_id),
    CONSTRAINT calendar_group_member_group_fk FOREIGN KEY (calendar_group_id) REFERENCES pm.calendar_group (id) ON DELETE CASCADE,
    CONSTRAINT calendar_group_member_employee_fk FOREIGN KEY (employee_id) REFERENCES pm.employee (id)
);
CREATE INDEX idx_calendar_group_member_employee ON pm.calendar_group_member (employee_id);
ALTER TABLE pm.calendar_group_member ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON pm.calendar_group_member USING (tenant_id = (nullif(current_setting('app.tenant_id', true), ''))::uuid)
    WITH CHECK (tenant_id = (nullif(current_setting('app.tenant_id', true), ''))::uuid);

INSERT INTO pm.code_prefix (tenant_id, code, name, prefix, digits, created_by)
SELECT t.tenant_id, 'calendar_group', 'Grup Kalender', 'MGK', 3, '00000000-0000-7000-8000-000000000000'
FROM (SELECT DISTINCT tenant_id FROM pm.code_prefix) t
WHERE NOT EXISTS (SELECT 1 FROM pm.code_prefix p WHERE p.tenant_id = t.tenant_id AND lower(p.code) = 'calendar_group');

DO $$ BEGIN
    IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'alir_pm_app') THEN
        GRANT SELECT, INSERT, UPDATE, DELETE ON pm.calendar_group, pm.calendar_group_member TO alir_pm_app;
    END IF;
END $$;
