-- Masters of the Corporate Calendar (Kalender Perusahaan; its events live in their own service, ALIR_CALENDAR_SERVICE):
--   holiday        Hari Libur: national holidays, collective leave and company holidays, for the whole company. Local
--                  holidays of part of a unit (a regional election) are another module's and only shown by the calendar.
--   work_calendar  Kalender Kerja: working days and hours of an Unit Organisasi on its clock; a unit without one follows
--                  its parent, up to the company default (the row without a unit).
--   agenda_type    Jenis Agenda: the kinds of calendar events (Rapat, Training, Town Hall, …) with their colour and icon;
--                  a restricted kind is made only by whoever manages company agendas (calendar.agenda).

CREATE TABLE pm.holiday (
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
    -- Holiday Attributes
    holiday_date            date         NOT NULL,           -- a calendar day, no time and no zone
    kind                    varchar(20)  NOT NULL,           -- national | joint (cuti bersama) | company
    CONSTRAINT holiday_pkey PRIMARY KEY (id),
    CONSTRAINT holiday_code_check CHECK (code ~ '^[A-Za-z0-9][A-Za-z0-9_-]*$'),
    CONSTRAINT holiday_name_check CHECK (btrim(name) <> ''),
    CONSTRAINT holiday_approval_level_check CHECK (approval_level_required IS NULL OR approval_level_required >= 1),
    CONSTRAINT holiday_validity_check CHECK (valid_from IS NULL OR valid_to IS NULL OR valid_to >= valid_from),
    CONSTRAINT holiday_delete_audit_check CHECK (is_deleted = (deleted_at IS NOT NULL) AND (NOT is_deleted OR deleted_by IS NOT NULL)),
    CONSTRAINT holiday_kind_check CHECK (kind IN ('national', 'joint', 'company')),
    CONSTRAINT holiday_date_check CHECK (holiday_date BETWEEN DATE '2000-01-01' AND DATE '2100-12-31')
);
CREATE UNIQUE INDEX holiday_code_ci ON pm.holiday (tenant_id, lower(code));
CREATE UNIQUE INDEX holiday_date_live ON pm.holiday (tenant_id, holiday_date) WHERE NOT is_deleted;
CREATE INDEX idx_holiday_active ON pm.holiday (tenant_id, is_active, is_deleted);
ALTER TABLE pm.holiday ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON pm.holiday USING (tenant_id = (nullif(current_setting('app.tenant_id', true), ''))::uuid)
    WITH CHECK (tenant_id = (nullif(current_setting('app.tenant_id', true), ''))::uuid);

CREATE TABLE pm.work_calendar (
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
    -- Work Calendar Attributes
    org_unit_id             uuid         NULL,               -- Unit Organisasi; NULL = the company default
    work_days               smallint[]   NOT NULL,           -- ISO weekdays 1 (Monday) … 7 (Sunday), ascending
    start_time              time         NOT NULL DEFAULT '08:00',   -- on the calendar's clock
    end_time                time         NOT NULL DEFAULT '17:00',
    time_zone               varchar(40)  NOT NULL DEFAULT 'Asia/Jakarta',  -- IANA zone (WIB, WITA, WIT, …)
    CONSTRAINT work_calendar_pkey PRIMARY KEY (id),
    CONSTRAINT work_calendar_code_check CHECK (code ~ '^[A-Za-z0-9][A-Za-z0-9_-]*$'),
    CONSTRAINT work_calendar_name_check CHECK (btrim(name) <> ''),
    CONSTRAINT work_calendar_approval_level_check CHECK (approval_level_required IS NULL OR approval_level_required >= 1),
    CONSTRAINT work_calendar_validity_check CHECK (valid_from IS NULL OR valid_to IS NULL OR valid_to >= valid_from),
    CONSTRAINT work_calendar_delete_audit_check CHECK (is_deleted = (deleted_at IS NOT NULL) AND (NOT is_deleted OR deleted_by IS NOT NULL)),
    CONSTRAINT work_calendar_days_check CHECK (cardinality(work_days) BETWEEN 1 AND 7 AND work_days <@ ARRAY[1, 2, 3, 4, 5, 6, 7]::smallint[]),
    CONSTRAINT work_calendar_hours_check CHECK (end_time > start_time),
    CONSTRAINT work_calendar_zone_check CHECK (time_zone ~ '^[A-Za-z_]+(/[A-Za-z0-9_+-]+){0,2}$'),
    CONSTRAINT work_calendar_unit_fk FOREIGN KEY (org_unit_id) REFERENCES pm.org_unit (id)
);
CREATE UNIQUE INDEX work_calendar_code_ci ON pm.work_calendar (tenant_id, lower(code));
-- One live calendar per unit, and one company default (the unit left empty).
CREATE UNIQUE INDEX work_calendar_unit_live ON pm.work_calendar (tenant_id, coalesce(org_unit_id, '00000000-0000-0000-0000-000000000000'::uuid)) WHERE NOT is_deleted;
CREATE INDEX idx_work_calendar_active ON pm.work_calendar (tenant_id, is_active, is_deleted);
CREATE INDEX idx_work_calendar_unit ON pm.work_calendar (org_unit_id);
ALTER TABLE pm.work_calendar ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON pm.work_calendar USING (tenant_id = (nullif(current_setting('app.tenant_id', true), ''))::uuid)
    WITH CHECK (tenant_id = (nullif(current_setting('app.tenant_id', true), ''))::uuid);

CREATE TABLE pm.agenda_type (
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
    -- Agenda Type Attributes
    color                   varchar(20)  NOT NULL DEFAULT 'blue',     -- one of the calendar's palette
    icon                    varchar(20)  NOT NULL DEFAULT 'calendar', -- one of the icons the pages can draw
    restricted              boolean      NOT NULL DEFAULT false,      -- only agenda managers (calendar.agenda) use it
    CONSTRAINT agenda_type_pkey PRIMARY KEY (id),
    CONSTRAINT agenda_type_code_check CHECK (code ~ '^[A-Za-z0-9][A-Za-z0-9_-]*$'),
    CONSTRAINT agenda_type_name_check CHECK (btrim(name) <> ''),
    CONSTRAINT agenda_type_approval_level_check CHECK (approval_level_required IS NULL OR approval_level_required >= 1),
    CONSTRAINT agenda_type_validity_check CHECK (valid_from IS NULL OR valid_to IS NULL OR valid_to >= valid_from),
    CONSTRAINT agenda_type_delete_audit_check CHECK (is_deleted = (deleted_at IS NOT NULL) AND (NOT is_deleted OR deleted_by IS NOT NULL)),
    CONSTRAINT agenda_type_color_check CHECK (color IN ('blue', 'green', 'orange', 'red', 'purple', 'teal', 'yellow', 'gray')),
    CONSTRAINT agenda_type_icon_check CHECK (icon IN ('calendar', 'people', 'presentation', 'training', 'flag', 'building', 'star', 'megaphone', 'heart', 'car'))
);
CREATE UNIQUE INDEX agenda_type_code_ci ON pm.agenda_type (tenant_id, lower(code));
CREATE UNIQUE INDEX agenda_type_name_live ON pm.agenda_type (tenant_id, lower(name)) WHERE NOT is_deleted;
CREATE INDEX idx_agenda_type_active ON pm.agenda_type (tenant_id, is_active, is_deleted);
ALTER TABLE pm.agenda_type ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON pm.agenda_type USING (tenant_id = (nullif(current_setting('app.tenant_id', true), ''))::uuid)
    WITH CHECK (tenant_id = (nullif(current_setting('app.tenant_id', true), ''))::uuid);

-- ---------------------------------------------------------------- Generated codes of every existing tenant
-- (the default agenda types and work calendar are added when a tenant is prepared, see internal/platform/tenant)
INSERT INTO pm.code_prefix (tenant_id, code, name, prefix, digits, created_by)
SELECT t.tenant_id, x.code, x.name, x.prefix, x.digits, '00000000-0000-7000-8000-000000000000'
FROM (SELECT DISTINCT tenant_id FROM pm.code_prefix) t
CROSS JOIN (VALUES ('holiday', 'Hari Libur', 'MHL', 4), ('work_calendar', 'Kalender Kerja', 'MKK', 3),
                   ('agenda_type', 'Jenis Agenda', 'MJA', 3)) AS x(code, name, prefix, digits)
WHERE NOT EXISTS (SELECT 1 FROM pm.code_prefix p WHERE p.tenant_id = t.tenant_id AND lower(p.code) = x.code);

DO $$ BEGIN
    IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'alir_pm_app') THEN
        GRANT SELECT, INSERT, UPDATE, DELETE ON pm.holiday, pm.work_calendar, pm.agenda_type TO alir_pm_app;
    END IF;
END $$;
