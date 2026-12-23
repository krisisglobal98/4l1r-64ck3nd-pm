-- Ticket Support, Tahap 0 (requirements 2026-12-23, decisions T1, T9, T16 and T18): the four masters of the helpdesk.
-- The tickets themselves are kept by ALIR_TICKETSUPPORT_SERVICE, which reads these at GET /pm/ticket-*.
--
--   pm.ticket_category    Kategori Tiket      menu pm.ticketCategory    prefix MKI
--   pm.ticket_priority    Prioritas & SLA     menu pm.ticketPriority    prefix MSL
--   pm.ticket_team        Tim Penanganan      menu pm.ticketTeam        prefix MTH
--   pm.ticket_resolution  Kode Penyelesaian   menu pm.ticketResolution  prefix MRS
--
-- Relations are kept as codes (as Tim Layanan Karyawan does): a code never changes once given.

-- ticket_category, two levels (a category and its subcategories):
--   parent_code       the category above (a top-level one), NULL for a top-level category
--   kind              incident (something broke) | request (something is asked for) | question
--   module_key        the ALIR module a category is about (T1: every module), e.g. accounting
--   approval          none | supervisor | coordinator: who approves a request before the team works it
--   confidential      only the team and the reporter read the ticket
--   priority_code     the priority a ticket starts with when the reporter gives no impact and urgency
--   response_minutes / resolve_minutes   targets that replace the priority's (e.g. a password reset in 60 minutes)
--   fields            extra form fields ([{key, label, type, required, choices}])
--   sort_order        the order in the reporter's list
CREATE TABLE pm.ticket_category (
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
    parent_code             varchar(40)   NULL,
    kind                    varchar(10)   NOT NULL DEFAULT 'incident',
    module_key              varchar(40)   NULL,
    approval                varchar(12)   NOT NULL DEFAULT 'none',
    confidential            boolean       NOT NULL DEFAULT false,
    priority_code           varchar(40)   NULL,
    response_minutes        integer       NULL,
    resolve_minutes         integer       NULL,
    fields                  jsonb         NOT NULL DEFAULT '[]',
    sort_order              integer       NOT NULL DEFAULT 0,
    CONSTRAINT ticket_category_pkey PRIMARY KEY (id),
    CONSTRAINT ticket_category_code_check CHECK (code ~ '^[A-Za-z0-9][A-Za-z0-9_-]*$'),
    CONSTRAINT ticket_category_name_check CHECK (btrim(name) <> ''),
    CONSTRAINT ticket_category_approval_level_check CHECK (approval_level_required IS NULL OR approval_level_required >= 1),
    CONSTRAINT ticket_category_validity_check CHECK (valid_from IS NULL OR valid_to IS NULL OR valid_to >= valid_from),
    CONSTRAINT ticket_category_delete_audit_check CHECK (is_deleted = (deleted_at IS NOT NULL) AND (NOT is_deleted OR deleted_by IS NOT NULL)),
    CONSTRAINT ticket_category_parent_check CHECK (parent_code IS NULL OR lower(parent_code) <> lower(code)),
    CONSTRAINT ticket_category_kind_check CHECK (kind IN ('incident', 'request', 'question')),
    CONSTRAINT ticket_category_module_check CHECK (module_key IS NULL OR module_key ~ '^[a-z][a-z0-9-]*$'),
    CONSTRAINT ticket_category_approval_check CHECK (approval IN ('none', 'supervisor', 'coordinator') AND (kind = 'request' OR approval = 'none')),
    CONSTRAINT ticket_category_sla_check CHECK ((response_minutes IS NULL OR response_minutes BETWEEN 1 AND 43200)
        AND (resolve_minutes IS NULL OR resolve_minutes BETWEEN 1 AND 43200)
        AND (response_minutes IS NULL OR resolve_minutes IS NULL OR resolve_minutes >= response_minutes)),
    CONSTRAINT ticket_category_fields_check CHECK (jsonb_typeof(fields) = 'array'),
    CONSTRAINT ticket_category_sort_check CHECK (sort_order BETWEEN 0 AND 9999)
);
CREATE UNIQUE INDEX ticket_category_code_ci ON pm.ticket_category (tenant_id, lower(code));
-- A name is unique among the categories of one parent ("Lainnya" may sit under several).
CREATE UNIQUE INDEX ticket_category_name_live ON pm.ticket_category (tenant_id, lower(coalesce(parent_code, '')), lower(name)) WHERE NOT is_deleted;
CREATE INDEX idx_ticket_category_active ON pm.ticket_category (tenant_id, is_active, is_deleted);

ALTER TABLE pm.ticket_category ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON pm.ticket_category USING (tenant_id = (SELECT nullif(current_setting('app.tenant_id', true), '')::uuid))
    WITH CHECK (tenant_id = (SELECT nullif(current_setting('app.tenant_id', true), '')::uuid));

-- ticket_priority, P1 (rank 1) to P4 by default:
--   rank              1 is the most urgent; one live priority per rank
--   color             the badge's colour (the calendar's palette)
--   response_minutes / resolve_minutes   targets in working minutes (around the clock when around_clock)
--   warn_percent      the share of a target used before the holder is warned (50–95)
--   escalate1_minutes / escalate2_minutes   minutes after a breach the coordinator, then the service manager, is told
--   matrix_cells      the impact × urgency cells that give this priority: '<person|unit|company>:<low|medium|high>'
CREATE TABLE pm.ticket_priority (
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
    rank                    smallint      NOT NULL,
    color                   varchar(10)   NOT NULL DEFAULT 'blue',
    response_minutes        integer       NOT NULL,
    resolve_minutes         integer       NOT NULL,
    around_clock            boolean       NOT NULL DEFAULT false,
    warn_percent            smallint      NOT NULL DEFAULT 75,
    escalate1_minutes       integer       NULL,
    escalate2_minutes       integer       NULL,
    matrix_cells            varchar(20)[] NOT NULL DEFAULT '{}',
    CONSTRAINT ticket_priority_pkey PRIMARY KEY (id),
    CONSTRAINT ticket_priority_code_check CHECK (code ~ '^[A-Za-z0-9][A-Za-z0-9_-]*$'),
    CONSTRAINT ticket_priority_name_check CHECK (btrim(name) <> ''),
    CONSTRAINT ticket_priority_approval_level_check CHECK (approval_level_required IS NULL OR approval_level_required >= 1),
    CONSTRAINT ticket_priority_validity_check CHECK (valid_from IS NULL OR valid_to IS NULL OR valid_to >= valid_from),
    CONSTRAINT ticket_priority_delete_audit_check CHECK (is_deleted = (deleted_at IS NOT NULL) AND (NOT is_deleted OR deleted_by IS NOT NULL)),
    CONSTRAINT ticket_priority_rank_check CHECK (rank BETWEEN 1 AND 9),
    CONSTRAINT ticket_priority_color_check CHECK (color IN ('blue', 'green', 'orange', 'red', 'purple', 'teal', 'yellow', 'gray')),
    CONSTRAINT ticket_priority_sla_check CHECK (response_minutes BETWEEN 1 AND 43200 AND resolve_minutes BETWEEN 1 AND 43200 AND resolve_minutes >= response_minutes),
    CONSTRAINT ticket_priority_warn_check CHECK (warn_percent BETWEEN 50 AND 95),
    CONSTRAINT ticket_priority_escalate_check CHECK ((escalate1_minutes IS NULL OR escalate1_minutes BETWEEN 1 AND 43200)
        AND (escalate2_minutes IS NULL OR (escalate1_minutes IS NOT NULL AND escalate2_minutes BETWEEN escalate1_minutes + 1 AND 43200)))
);
CREATE UNIQUE INDEX ticket_priority_code_ci ON pm.ticket_priority (tenant_id, lower(code));
CREATE UNIQUE INDEX ticket_priority_name_live ON pm.ticket_priority (tenant_id, lower(name)) WHERE NOT is_deleted;
CREATE UNIQUE INDEX ticket_priority_rank_live ON pm.ticket_priority (tenant_id, rank) WHERE NOT is_deleted;
CREATE INDEX idx_ticket_priority_active ON pm.ticket_priority (tenant_id, is_active, is_deleted);

ALTER TABLE pm.ticket_priority ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON pm.ticket_priority USING (tenant_id = (SELECT nullif(current_setting('app.tenant_id', true), '')::uuid))
    WITH CHECK (tenant_id = (SELECT nullif(current_setting('app.tenant_id', true), '')::uuid));

-- ticket_team (T18: a team per category and per work location):
--   category_codes     the categories the team works (a category's subcategories too, unless another team names them)
--   work_location_codes   the locations it works them for; empty for the central team
--   central            the team that works its categories at every location no other team covers (one per category)
--   member_codes       its agents (Karyawan; an agent also needs an Auth account, T9)
--   coordinator_codes  the members who assign tickets and receive breaches
--   unit_code          the org unit whose Kalender Kerja times the SLA (NULL: the company's calendar)
CREATE TABLE pm.ticket_team (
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
    category_codes          varchar(40)[] NOT NULL DEFAULT '{}',
    work_location_codes     varchar(40)[] NOT NULL DEFAULT '{}',
    central                 boolean       NOT NULL DEFAULT false,
    member_codes            varchar(40)[] NOT NULL DEFAULT '{}',
    coordinator_codes       varchar(40)[] NOT NULL DEFAULT '{}',
    unit_code               varchar(40)   NULL,
    CONSTRAINT ticket_team_pkey PRIMARY KEY (id),
    CONSTRAINT ticket_team_code_check CHECK (code ~ '^[A-Za-z0-9][A-Za-z0-9_-]*$'),
    CONSTRAINT ticket_team_name_check CHECK (btrim(name) <> ''),
    CONSTRAINT ticket_team_approval_level_check CHECK (approval_level_required IS NULL OR approval_level_required >= 1),
    CONSTRAINT ticket_team_validity_check CHECK (valid_from IS NULL OR valid_to IS NULL OR valid_to >= valid_from),
    CONSTRAINT ticket_team_delete_audit_check CHECK (is_deleted = (deleted_at IS NOT NULL) AND (NOT is_deleted OR deleted_by IS NOT NULL)),
    CONSTRAINT ticket_team_category_check CHECK (cardinality(category_codes) > 0),
    CONSTRAINT ticket_team_scope_check CHECK (central = (cardinality(work_location_codes) = 0)),
    CONSTRAINT ticket_team_coordinator_check CHECK (coordinator_codes <@ member_codes)
);
CREATE UNIQUE INDEX ticket_team_code_ci ON pm.ticket_team (tenant_id, lower(code));
CREATE UNIQUE INDEX ticket_team_name_live ON pm.ticket_team (tenant_id, lower(name)) WHERE NOT is_deleted;
CREATE INDEX idx_ticket_team_active ON pm.ticket_team (tenant_id, is_active, is_deleted);

ALTER TABLE pm.ticket_team ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON pm.ticket_team USING (tenant_id = (SELECT nullif(current_setting('app.tenant_id', true), '')::uuid))
    WITH CHECK (tenant_id = (SELECT nullif(current_setting('app.tenant_id', true), '')::uuid));

-- ticket_resolution: how a ticket ended, for the root-cause report.
--   outcome   resolved | workaround | answered | not_reproducible | duplicate | rejected
CREATE TABLE pm.ticket_resolution (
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
    outcome                 varchar(20)   NOT NULL DEFAULT 'resolved',
    sort_order              integer       NOT NULL DEFAULT 0,
    CONSTRAINT ticket_resolution_pkey PRIMARY KEY (id),
    CONSTRAINT ticket_resolution_code_check CHECK (code ~ '^[A-Za-z0-9][A-Za-z0-9_-]*$'),
    CONSTRAINT ticket_resolution_name_check CHECK (btrim(name) <> ''),
    CONSTRAINT ticket_resolution_approval_level_check CHECK (approval_level_required IS NULL OR approval_level_required >= 1),
    CONSTRAINT ticket_resolution_validity_check CHECK (valid_from IS NULL OR valid_to IS NULL OR valid_to >= valid_from),
    CONSTRAINT ticket_resolution_delete_audit_check CHECK (is_deleted = (deleted_at IS NOT NULL) AND (NOT is_deleted OR deleted_by IS NOT NULL)),
    CONSTRAINT ticket_resolution_outcome_check CHECK (outcome IN ('resolved', 'workaround', 'answered', 'not_reproducible', 'duplicate', 'rejected')),
    CONSTRAINT ticket_resolution_sort_check CHECK (sort_order BETWEEN 0 AND 9999)
);
CREATE UNIQUE INDEX ticket_resolution_code_ci ON pm.ticket_resolution (tenant_id, lower(code));
CREATE UNIQUE INDEX ticket_resolution_name_live ON pm.ticket_resolution (tenant_id, lower(name)) WHERE NOT is_deleted;
CREATE INDEX idx_ticket_resolution_active ON pm.ticket_resolution (tenant_id, is_active, is_deleted);

ALTER TABLE pm.ticket_resolution ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON pm.ticket_resolution USING (tenant_id = (SELECT nullif(current_setting('app.tenant_id', true), '')::uuid))
    WITH CHECK (tenant_id = (SELECT nullif(current_setting('app.tenant_id', true), '')::uuid));

INSERT INTO pm.code_prefix (tenant_id, code, name, prefix, digits, created_by)
SELECT t.tenant_id, x.code, x.name, x.prefix, 3, '00000000-0000-7000-8000-000000000000'
FROM (SELECT DISTINCT tenant_id FROM pm.code_prefix) t
CROSS JOIN (VALUES ('ticket_category', 'Kategori Tiket', 'MKI'), ('ticket_priority', 'Prioritas & SLA', 'MSL'),
    ('ticket_team', 'Tim Penanganan', 'MTH'), ('ticket_resolution', 'Kode Penyelesaian', 'MRS')) x (code, name, prefix)
WHERE NOT EXISTS (SELECT 1 FROM pm.code_prefix p WHERE p.tenant_id = t.tenant_id AND lower(p.code) = x.code);

DO $$ BEGIN
    IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'alir_pm_app') THEN
        GRANT SELECT, INSERT, UPDATE, DELETE ON pm.ticket_category, pm.ticket_priority, pm.ticket_team, pm.ticket_resolution TO alir_pm_app;
    END IF;
END $$;
