-- Project Management, Tahap 0 (requirements 2026-12-24, decisions P1–P10): the three masters of the module. The projects
-- themselves are kept by ALIR_PROJECT_SERVICE, which reads these at GET /pm/project-*.
--
--   pm.project_status    Status Tugas      menu pm.projectStatus    prefix MSG
--   pm.project_template  Template Proyek   menu pm.projectTemplate  prefix MTR
--   pm.project_type      Jenis Proyek      menu pm.projectType      prefix MJY
--
-- Relations are kept as codes (as Kategori Tiket does): a code never changes once given. A project copies its template
-- when it is made, so changing these masters never changes a running project.

-- project_status, a step of the board:
--   category     todo (not started) | doing | done: what progress and the reports across projects read
--   color        the status pill's colour (the calendar's palette)
--   sort_order   the order in lists (0: none given, last)
CREATE TABLE pm.project_status (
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
    category                varchar(10)   NOT NULL,
    color                   varchar(10)   NOT NULL DEFAULT 'gray',
    sort_order              integer       NOT NULL DEFAULT 0,
    CONSTRAINT project_status_pkey PRIMARY KEY (id),
    CONSTRAINT project_status_code_check CHECK (code ~ '^[A-Za-z0-9][A-Za-z0-9_-]*$'),
    CONSTRAINT project_status_name_check CHECK (btrim(name) <> ''),
    CONSTRAINT project_status_approval_level_check CHECK (approval_level_required IS NULL OR approval_level_required >= 1),
    CONSTRAINT project_status_validity_check CHECK (valid_from IS NULL OR valid_to IS NULL OR valid_to >= valid_from),
    CONSTRAINT project_status_delete_audit_check CHECK (is_deleted = (deleted_at IS NOT NULL) AND (NOT is_deleted OR deleted_by IS NOT NULL)),
    CONSTRAINT project_status_category_check CHECK (category IN ('todo', 'doing', 'done')),
    CONSTRAINT project_status_sort_check CHECK (sort_order BETWEEN 0 AND 9999)
);
CREATE UNIQUE INDEX project_status_code_ci ON pm.project_status (tenant_id, lower(code));
CREATE UNIQUE INDEX project_status_name_live ON pm.project_status (tenant_id, lower(name)) WHERE NOT is_deleted;
CREATE INDEX idx_project_status_active ON pm.project_status (tenant_id, is_active, is_deleted);

ALTER TABLE pm.project_status ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON pm.project_status USING (tenant_id = (SELECT nullif(current_setting('app.tenant_id', true), '')::uuid))
    WITH CHECK (tenant_id = (SELECT nullif(current_setting('app.tenant_id', true), '')::uuid));

-- project_template, what a new project starts with:
--   method       kanban | scrum | phased (tahap, milestone, Gantt)
--   statuses     the board, in order: [{statusCode, columnName, wipLimit}]; rows with the same columnName share one
--                column, no columnName: a column named after the status
--   labels       the labels of the project
--   phases       only phased: [{name, days}], days = working days
--   tasks        the first work items: [{title, kind: story|task|bug, phase}]
--   sort_order   the order in lists (0: none given, last); the first is offered when a Jenis Proyek names no template
--                (Kanban, P1)
CREATE TABLE pm.project_template (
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
    method                  varchar(10)   NOT NULL DEFAULT 'kanban',
    statuses                jsonb         NOT NULL DEFAULT '[]',
    labels                  text[]        NOT NULL DEFAULT '{}',
    phases                  jsonb         NOT NULL DEFAULT '[]',
    tasks                   jsonb         NOT NULL DEFAULT '[]',
    sort_order              integer       NOT NULL DEFAULT 0,
    CONSTRAINT project_template_pkey PRIMARY KEY (id),
    CONSTRAINT project_template_code_check CHECK (code ~ '^[A-Za-z0-9][A-Za-z0-9_-]*$'),
    CONSTRAINT project_template_name_check CHECK (btrim(name) <> ''),
    CONSTRAINT project_template_approval_level_check CHECK (approval_level_required IS NULL OR approval_level_required >= 1),
    CONSTRAINT project_template_validity_check CHECK (valid_from IS NULL OR valid_to IS NULL OR valid_to >= valid_from),
    CONSTRAINT project_template_delete_audit_check CHECK (is_deleted = (deleted_at IS NOT NULL) AND (NOT is_deleted OR deleted_by IS NOT NULL)),
    CONSTRAINT project_template_method_check CHECK (method IN ('kanban', 'scrum', 'phased')),
    CONSTRAINT project_template_statuses_check CHECK (jsonb_typeof(statuses) = 'array' AND jsonb_array_length(statuses) BETWEEN 2 AND 12),
    CONSTRAINT project_template_phases_check CHECK (jsonb_typeof(phases) = 'array' AND (method = 'phased' OR phases = '[]'::jsonb)),
    CONSTRAINT project_template_tasks_check CHECK (jsonb_typeof(tasks) = 'array'),
    CONSTRAINT project_template_sort_check CHECK (sort_order BETWEEN 0 AND 9999)
);
CREATE UNIQUE INDEX project_template_code_ci ON pm.project_template (tenant_id, lower(code));
CREATE UNIQUE INDEX project_template_name_live ON pm.project_template (tenant_id, lower(name)) WHERE NOT is_deleted;
CREATE INDEX idx_project_template_active ON pm.project_template (tenant_id, is_active, is_deleted);

ALTER TABLE pm.project_template ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON pm.project_template USING (tenant_id = (SELECT nullif(current_setting('app.tenant_id', true), '')::uuid))
    WITH CHECK (tenant_id = (SELECT nullif(current_setting('app.tenant_id', true), '')::uuid));

-- project_type:
--   template_code   the template offered for this kind of project
--   sort_order      the order in lists (0: none given, last)
CREATE TABLE pm.project_type (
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
    template_code           varchar(40)   NULL,
    sort_order              integer       NOT NULL DEFAULT 0,
    CONSTRAINT project_type_pkey PRIMARY KEY (id),
    CONSTRAINT project_type_code_check CHECK (code ~ '^[A-Za-z0-9][A-Za-z0-9_-]*$'),
    CONSTRAINT project_type_name_check CHECK (btrim(name) <> ''),
    CONSTRAINT project_type_approval_level_check CHECK (approval_level_required IS NULL OR approval_level_required >= 1),
    CONSTRAINT project_type_validity_check CHECK (valid_from IS NULL OR valid_to IS NULL OR valid_to >= valid_from),
    CONSTRAINT project_type_delete_audit_check CHECK (is_deleted = (deleted_at IS NOT NULL) AND (NOT is_deleted OR deleted_by IS NOT NULL)),
    CONSTRAINT project_type_sort_check CHECK (sort_order BETWEEN 0 AND 9999)
);
CREATE UNIQUE INDEX project_type_code_ci ON pm.project_type (tenant_id, lower(code));
CREATE UNIQUE INDEX project_type_name_live ON pm.project_type (tenant_id, lower(name)) WHERE NOT is_deleted;
CREATE INDEX idx_project_type_active ON pm.project_type (tenant_id, is_active, is_deleted);

ALTER TABLE pm.project_type ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON pm.project_type USING (tenant_id = (SELECT nullif(current_setting('app.tenant_id', true), '')::uuid))
    WITH CHECK (tenant_id = (SELECT nullif(current_setting('app.tenant_id', true), '')::uuid));

INSERT INTO pm.code_prefix (tenant_id, code, name, prefix, digits, created_by)
SELECT t.tenant_id, x.code, x.name, x.prefix, 3, '00000000-0000-7000-8000-000000000000'
FROM (SELECT DISTINCT tenant_id FROM pm.code_prefix) t
CROSS JOIN (VALUES ('project_type', 'Jenis Proyek', 'MJY'), ('project_status', 'Status Tugas', 'MSG'),
    ('project_template', 'Template Proyek', 'MTR')) x (code, name, prefix)
WHERE NOT EXISTS (SELECT 1 FROM pm.code_prefix p WHERE p.tenant_id = t.tenant_id AND lower(p.code) = x.code);

DO $$ BEGIN
    IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'alir_pm_app') THEN
        GRANT SELECT, INSERT, UPDATE, DELETE ON pm.project_type, pm.project_status, pm.project_template TO alir_pm_app;
    END IF;
END $$;
