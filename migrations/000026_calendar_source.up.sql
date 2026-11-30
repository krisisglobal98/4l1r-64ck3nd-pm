-- Sumber Kalender (Kalender Perusahaan, menu pm.calendarSource): the modules that show their entries on the company
-- calendar — Meeting Room now; Cuti, Proyek, Sales later. Each one serves GET <feed_url>?from=&to= in the calendar's
-- entry format; the calendar service reads it with the token of the person looking, so the module itself decides what
-- that person may see. Registering a module is one record here. A global master: the URLs belong to the installation,
-- not to a company, and only a platform admin changes them.

CREATE TABLE pm.calendar_source (
    id                      uuid         NOT NULL DEFAULT pm.uuid_v7(),
    code                    varchar(40)  NOT NULL,
    name                    varchar(150) NOT NULL,
    description             varchar(500) NULL,
    source_key              varchar(30)  NOT NULL,           -- short key the entries carry, e.g. mr
    feed_url                varchar(300) NOT NULL,           -- absolute http(s) URL of the feed
    menu_key                varchar(80)  NULL,               -- read right on this menu needed to see the source (null: everyone)
    color                   varchar(20)  NOT NULL DEFAULT 'teal',
    icon                    varchar(30)  NOT NULL DEFAULT 'calendar',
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
    CONSTRAINT calendar_source_pkey PRIMARY KEY (id),
    CONSTRAINT calendar_source_code_check CHECK (code ~ '^[A-Za-z0-9][A-Za-z0-9_-]*$'),
    CONSTRAINT calendar_source_name_check CHECK (btrim(name) <> ''),
    CONSTRAINT calendar_source_key_check CHECK (source_key ~ '^[a-z][a-z0-9-]*$'),
    CONSTRAINT calendar_source_url_check CHECK (feed_url ~ '^https?://'),
    CONSTRAINT calendar_source_approval_level_check CHECK (approval_level_required IS NULL OR approval_level_required >= 1),
    CONSTRAINT calendar_source_validity_check CHECK (valid_from IS NULL OR valid_to IS NULL OR valid_to >= valid_from),
    CONSTRAINT calendar_source_delete_audit_check CHECK (is_deleted = (deleted_at IS NOT NULL) AND (NOT is_deleted OR deleted_by IS NOT NULL))
);
CREATE UNIQUE INDEX calendar_source_code_ci ON pm.calendar_source (lower(code));
CREATE UNIQUE INDEX calendar_source_key_live ON pm.calendar_source (source_key) WHERE NOT is_deleted;
CREATE INDEX idx_calendar_source_active ON pm.calendar_source (is_active, is_deleted);

DO $$ BEGIN
    IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'alir_pm_app') THEN
        GRANT SELECT, INSERT, UPDATE, DELETE ON pm.calendar_source TO alir_pm_app;
    END IF;
END $$;
