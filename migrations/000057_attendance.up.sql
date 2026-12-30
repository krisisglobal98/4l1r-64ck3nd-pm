-- Absensi (concept 2026-12-30, decisions A1-A10), Tahap 0: what a schedule, an attendance day and a leave are made of. The
-- schedules, punches, balances and requests are kept by ALIR_ATTENDANCE_SERVICE, which reads these at GET /pm/work-shifts,
-- /pm/work-patterns, /pm/attendance-codes and /pm/leave-types.
--
--   pm.work_shift        Shift Kerja           menu pm.workShift        prefix MSF (extended)
--   pm.work_pattern      Pola Jadwal           menu pm.workPattern      prefix MJW
--   pm.attendance_code   Kode Kehadiran        menu pm.attendanceCode   prefix MKH
--   pm.leave_type        Jenis Cuti dan Izin   menu pm.leaveType        prefix MJC
--
-- Relations are kept as codes (as Kategori Tiket does): a code never changes once given.

-- work_shift, new: minutes, all counted on the wall clock of the work place.
--   break_start, break_minutes   the break, not working time; break_start NULL: taken freely within the shift
--   late_tolerance               a punch up to so many minutes after the start is on time
--   early_tolerance              a punch up to so many minutes before the end is not leaving early
--   window_before, window_after  a punch belongs to the shift from so many minutes before its start until so many after its
--                                end. Shift and windows together never pass 24 hours, so the same shift on two days in a
--                                row never claims one punch twice.
ALTER TABLE pm.work_shift
    ADD COLUMN break_start     time    NULL,
    ADD COLUMN break_minutes   integer NOT NULL DEFAULT 0,
    ADD COLUMN late_tolerance  integer NOT NULL DEFAULT 0,
    ADD COLUMN early_tolerance integer NOT NULL DEFAULT 0,
    ADD COLUMN window_before   integer NOT NULL DEFAULT 0,
    ADD COLUMN window_after    integer NOT NULL DEFAULT 0;

-- The shifts already there: 3 hours before and 6 hours after, less for a shift that leaves less of the day.
UPDATE pm.work_shift w SET window_before = least(180, x.free / 3), window_after = least(360, x.free - least(180, x.free / 3))
FROM (SELECT id, 1440 - CASE WHEN end_time > start_time THEN 0 ELSE 1440 END - (extract(epoch FROM end_time - start_time) / 60)::integer AS free FROM pm.work_shift) x
WHERE x.id = w.id;

ALTER TABLE pm.work_shift
    ALTER COLUMN window_before SET DEFAULT 180,
    ALTER COLUMN window_after SET DEFAULT 360,
    ADD CONSTRAINT work_shift_break_check CHECK (break_minutes BETWEEN 0 AND 480 AND (break_start IS NULL OR break_minutes > 0)),
    ADD CONSTRAINT work_shift_tolerance_check CHECK (late_tolerance BETWEEN 0 AND 240 AND early_tolerance BETWEEN 0 AND 240),
    ADD CONSTRAINT work_shift_window_check CHECK (window_before >= 0 AND window_after >= 0 AND window_before + window_after
        + (extract(epoch FROM end_time - start_time) / 60)::integer + CASE WHEN end_time > start_time THEN 0 ELSE 1440 END <= 1440);

-- work_pattern, a cycle of days that repeats:
--   anchor         monday: day 1 is a Monday, whole weeks only (office hours) | start: day 1 is the date the pattern is
--                  given to someone (rotations of any length)
--   days           the cycle in order: [{shiftCode}], shiftCode null = a day off
--   follow_holiday an official holiday of the unit's Kalender Kerja is a day off (offices yes, rotations usually no)
CREATE TABLE pm.work_pattern (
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
    anchor                  varchar(10)   NOT NULL DEFAULT 'monday',
    days                    jsonb         NOT NULL,
    follow_holiday          boolean       NOT NULL DEFAULT true,
    sort_order              integer       NOT NULL DEFAULT 0,
    CONSTRAINT work_pattern_pkey PRIMARY KEY (id),
    CONSTRAINT work_pattern_code_check CHECK (code ~ '^[A-Za-z0-9][A-Za-z0-9_-]*$'),
    CONSTRAINT work_pattern_name_check CHECK (btrim(name) <> ''),
    CONSTRAINT work_pattern_approval_level_check CHECK (approval_level_required IS NULL OR approval_level_required >= 1),
    CONSTRAINT work_pattern_validity_check CHECK (valid_from IS NULL OR valid_to IS NULL OR valid_to >= valid_from),
    CONSTRAINT work_pattern_delete_audit_check CHECK (is_deleted = (deleted_at IS NOT NULL) AND (NOT is_deleted OR deleted_by IS NOT NULL)),
    CONSTRAINT work_pattern_anchor_check CHECK (anchor IN ('monday', 'start')),
    CONSTRAINT work_pattern_days_check CHECK (CASE WHEN jsonb_typeof(days) = 'array' THEN jsonb_array_length(days) BETWEEN 1 AND 62
        AND (anchor = 'start' OR jsonb_array_length(days) % 7 = 0) ELSE false END),
    CONSTRAINT work_pattern_sort_check CHECK (sort_order BETWEEN 0 AND 9999)
);
CREATE UNIQUE INDEX work_pattern_code_ci ON pm.work_pattern (tenant_id, lower(code));
CREATE UNIQUE INDEX work_pattern_name_live ON pm.work_pattern (tenant_id, lower(name)) WHERE NOT is_deleted;
CREATE INDEX idx_work_pattern_active ON pm.work_pattern (tenant_id, is_active, is_deleted);

ALTER TABLE pm.work_pattern ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON pm.work_pattern USING (tenant_id = (SELECT nullif(current_setting('app.tenant_id', true), '')::uuid))
    WITH CHECK (tenant_id = (SELECT nullif(current_setting('app.tenant_id', true), '')::uuid));

-- attendance_code, what a day counts as:
--   symbol          the short mark in recaps (H, S, M)
--   category        which result of the daily calculation it stands for (see package attendance); the first active code of
--                   a category is the one the calculation uses
--   counts_workday  counted in the days worked
--   paid            the day is paid
--   cuts_wage       the day is taken off a monthly wage; never together with paid
CREATE TABLE pm.attendance_code (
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
    symbol                  varchar(5)    NOT NULL,
    category                varchar(12)   NOT NULL,
    counts_workday          boolean       NOT NULL DEFAULT false,
    paid                    boolean       NOT NULL DEFAULT false,
    cuts_wage               boolean       NOT NULL DEFAULT false,
    color                   varchar(10)   NOT NULL DEFAULT 'gray',
    sort_order              integer       NOT NULL DEFAULT 0,
    CONSTRAINT attendance_code_pkey PRIMARY KEY (id),
    CONSTRAINT attendance_code_code_check CHECK (code ~ '^[A-Za-z0-9][A-Za-z0-9_-]*$'),
    CONSTRAINT attendance_code_name_check CHECK (btrim(name) <> ''),
    CONSTRAINT attendance_code_approval_level_check CHECK (approval_level_required IS NULL OR approval_level_required >= 1),
    CONSTRAINT attendance_code_validity_check CHECK (valid_from IS NULL OR valid_to IS NULL OR valid_to >= valid_from),
    CONSTRAINT attendance_code_delete_audit_check CHECK (is_deleted = (deleted_at IS NOT NULL) AND (NOT is_deleted OR deleted_by IS NOT NULL)),
    CONSTRAINT attendance_code_symbol_check CHECK (symbol ~ '^[A-Z0-9]+$'),
    CONSTRAINT attendance_code_category_check CHECK (category IN ('present', 'incomplete', 'unexplained', 'absent', 'leave', 'permit', 'sick', 'duty', 'dayoff', 'holiday')),
    CONSTRAINT attendance_code_wage_check CHECK (NOT (paid AND cuts_wage)),
    CONSTRAINT attendance_code_sort_check CHECK (sort_order BETWEEN 0 AND 9999)
);
CREATE UNIQUE INDEX attendance_code_code_ci ON pm.attendance_code (tenant_id, lower(code));
CREATE UNIQUE INDEX attendance_code_name_live ON pm.attendance_code (tenant_id, lower(name)) WHERE NOT is_deleted;
CREATE UNIQUE INDEX attendance_code_symbol_live ON pm.attendance_code (tenant_id, symbol) WHERE NOT is_deleted;
CREATE INDEX idx_attendance_code_active ON pm.attendance_code (tenant_id, is_active, is_deleted);

ALTER TABLE pm.attendance_code ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON pm.attendance_code USING (tenant_id = (SELECT nullif(current_setting('app.tenant_id', true), '')::uuid))
    WITH CHECK (tenant_id = (SELECT nullif(current_setting('app.tenant_id', true), '')::uuid));

-- leave_type, one master for cuti and izin (A5):
--   attendance_code      what an approved day counts as (a code of category leave, permit or sick)
--   quota_kind           yearly: a balance issued every 1 January (A6) | event: at most quota each time | none: no limit
--   quota, quota_unit    in halves of a day; month only per event (maternity)
--   day_count            workday: days of the employee's own schedule | calendar: every day
--   prorate              yearly: the first year is issued by the months left
--   carry_max            yearly: days taken into the next year; carry_months: how long they last, NULL = all year
--   debt_max             yearly: days that may be taken before they are earned; 0 = no debt (A7)
--   min_service_months, max_times (in the whole employment), gender, marital: who may ask
--   document_rule        none | optional | required; required above document_after_days days
--   medical              the document is medical: opened only by a holder of the explicit menu attendance.medical
--   notice_days          asked at least so many days before; backdate_days: may still be asked so many days after
--   approval_steps       supervisor, supervisor2, hr in this order (A8)
--   self_request         the employee asks in Employee Self Service; otherwise HR records it
CREATE TABLE pm.leave_type (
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
    category                varchar(12)   NOT NULL,
    attendance_code         varchar(40)   NOT NULL,
    quota_kind              varchar(10)   NOT NULL DEFAULT 'none',
    quota                   numeric(5, 1) NULL,
    quota_unit              varchar(10)   NOT NULL DEFAULT 'day',
    day_count               varchar(10)   NOT NULL DEFAULT 'workday',
    half_day                boolean       NOT NULL DEFAULT false,
    prorate                 boolean       NOT NULL DEFAULT false,
    carry_max               numeric(5, 1) NOT NULL DEFAULT 0,
    carry_months            integer       NULL,
    debt_max                numeric(5, 1) NOT NULL DEFAULT 0,
    min_service_months      integer       NOT NULL DEFAULT 0,
    max_times               integer       NULL,
    gender                  varchar(10)   NOT NULL DEFAULT 'any',
    marital                 varchar(10)   NOT NULL DEFAULT 'any',
    document_rule           varchar(10)   NOT NULL DEFAULT 'none',
    document_name           varchar(100)  NULL,
    document_after_days     integer       NOT NULL DEFAULT 0,
    medical                 boolean       NOT NULL DEFAULT false,
    notice_days             integer       NOT NULL DEFAULT 0,
    backdate_days           integer       NOT NULL DEFAULT 0,
    approval_steps          text[]        NOT NULL DEFAULT '{supervisor}',
    self_request            boolean       NOT NULL DEFAULT true,
    legal_basis             varchar(200)  NULL,
    sort_order              integer       NOT NULL DEFAULT 0,
    CONSTRAINT leave_type_pkey PRIMARY KEY (id),
    CONSTRAINT leave_type_code_check CHECK (code ~ '^[A-Za-z0-9][A-Za-z0-9_-]*$'),
    CONSTRAINT leave_type_name_check CHECK (btrim(name) <> ''),
    CONSTRAINT leave_type_approval_level_check CHECK (approval_level_required IS NULL OR approval_level_required >= 1),
    CONSTRAINT leave_type_validity_check CHECK (valid_from IS NULL OR valid_to IS NULL OR valid_to >= valid_from),
    CONSTRAINT leave_type_delete_audit_check CHECK (is_deleted = (deleted_at IS NOT NULL) AND (NOT is_deleted OR deleted_by IS NOT NULL)),
    CONSTRAINT leave_type_category_check CHECK (category IN ('annual', 'long', 'maternity', 'important', 'sick', 'permit', 'unpaid')),
    CONSTRAINT leave_type_quota_check CHECK (quota_kind IN ('yearly', 'event', 'none') AND (quota_kind = 'none') = (quota IS NULL) AND (quota IS NULL OR (quota > 0 AND quota <= 366))),
    CONSTRAINT leave_type_unit_check CHECK (quota_unit IN ('day', 'month') AND (quota_unit = 'day' OR (quota_kind = 'event' AND day_count = 'calendar'))),
    CONSTRAINT leave_type_count_check CHECK (day_count IN ('workday', 'calendar') AND (NOT half_day OR day_count = 'workday')),
    CONSTRAINT leave_type_yearly_check CHECK (quota_kind = 'yearly' OR (NOT prorate AND carry_max = 0 AND debt_max = 0)),
    CONSTRAINT leave_type_carry_check CHECK (carry_max >= 0 AND debt_max >= 0 AND (carry_months IS NULL OR (carry_max > 0 AND carry_months BETWEEN 1 AND 12))),
    CONSTRAINT leave_type_who_check CHECK (gender IN ('any', 'male', 'female') AND marital IN ('any', 'married', 'single') AND min_service_months >= 0 AND (max_times IS NULL OR max_times >= 1)),
    CONSTRAINT leave_type_document_check CHECK (document_rule IN ('none', 'optional', 'required') AND document_after_days >= 0
        AND (document_rule <> 'none' OR (document_name IS NULL AND NOT medical)) AND (document_rule = 'required' OR document_after_days = 0)),
    CONSTRAINT leave_type_when_check CHECK (notice_days >= 0 AND backdate_days >= 0),
    CONSTRAINT leave_type_steps_check CHECK (approval_steps <@ ARRAY['supervisor', 'supervisor2', 'hr'] AND cardinality(approval_steps) >= 1),
    CONSTRAINT leave_type_sort_check CHECK (sort_order BETWEEN 0 AND 9999)
);
CREATE UNIQUE INDEX leave_type_code_ci ON pm.leave_type (tenant_id, lower(code));
CREATE UNIQUE INDEX leave_type_name_live ON pm.leave_type (tenant_id, lower(name)) WHERE NOT is_deleted;
CREATE INDEX idx_leave_type_active ON pm.leave_type (tenant_id, is_active, is_deleted);

ALTER TABLE pm.leave_type ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON pm.leave_type USING (tenant_id = (SELECT nullif(current_setting('app.tenant_id', true), '')::uuid))
    WITH CHECK (tenant_id = (SELECT nullif(current_setting('app.tenant_id', true), '')::uuid));

INSERT INTO pm.code_prefix (tenant_id, code, name, prefix, digits, created_by)
SELECT t.tenant_id, x.code, x.name, x.prefix, 3, '00000000-0000-7000-8000-000000000000'
FROM (SELECT DISTINCT tenant_id FROM pm.code_prefix) t
CROSS JOIN (VALUES ('work_pattern', 'Pola Jadwal', 'MJW'), ('attendance_code', 'Kode Kehadiran', 'MKH'),
    ('leave_type', 'Jenis Cuti dan Izin', 'MJC')) x (code, name, prefix)
WHERE NOT EXISTS (SELECT 1 FROM pm.code_prefix p WHERE p.tenant_id = t.tenant_id AND lower(p.code) = x.code);

DO $$ BEGIN
    IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'alir_pm_app') THEN
        GRANT SELECT, INSERT, UPDATE, DELETE ON pm.work_pattern, pm.attendance_code, pm.leave_type TO alir_pm_app;
    END IF;
END $$;
