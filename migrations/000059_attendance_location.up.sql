-- Absensi (concept 2026-12-30), Tahap 6: where an employee may record their attendance with a phone. Who may do so, and what
-- they recorded, is kept by ALIR_ATTENDANCE_SERVICE, which reads this at GET /pm/attendance-locations.
--
--   pm.attendance_location   Lokasi Absen   menu pm.attendanceLocation   prefix MLN
--
--   latitude, longitude   the middle of the place, in degrees (WGS 84)
--   radius_m              so many metres around it count as being there
--   work_location_code    the Lokasi Kerja it belongs to; one may have several (each gate of a site)
CREATE TABLE pm.attendance_location (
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
    work_location_code      varchar(40)   NOT NULL,
    latitude                numeric(9, 6) NOT NULL,
    longitude               numeric(9, 6) NOT NULL,
    radius_m                integer       NOT NULL DEFAULT 100,
    CONSTRAINT attendance_location_pkey PRIMARY KEY (id),
    CONSTRAINT attendance_location_code_check CHECK (code ~ '^[A-Za-z0-9][A-Za-z0-9_-]*$'),
    CONSTRAINT attendance_location_name_check CHECK (btrim(name) <> ''),
    CONSTRAINT attendance_location_approval_level_check CHECK (approval_level_required IS NULL OR approval_level_required >= 1),
    CONSTRAINT attendance_location_validity_check CHECK (valid_from IS NULL OR valid_to IS NULL OR valid_to >= valid_from),
    CONSTRAINT attendance_location_delete_audit_check CHECK (is_deleted = (deleted_at IS NOT NULL) AND (NOT is_deleted OR deleted_by IS NOT NULL)),
    CONSTRAINT attendance_location_point_check CHECK (latitude BETWEEN -90 AND 90 AND longitude BETWEEN -180 AND 180 AND (latitude <> 0 OR longitude <> 0)),
    CONSTRAINT attendance_location_radius_check CHECK (radius_m BETWEEN 20 AND 5000)
);
CREATE UNIQUE INDEX attendance_location_code_ci ON pm.attendance_location (tenant_id, lower(code));
CREATE UNIQUE INDEX attendance_location_name_live ON pm.attendance_location (tenant_id, lower(name)) WHERE NOT is_deleted;
CREATE INDEX idx_attendance_location_active ON pm.attendance_location (tenant_id, is_active, is_deleted);

ALTER TABLE pm.attendance_location ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON pm.attendance_location USING (tenant_id = (SELECT nullif(current_setting('app.tenant_id', true), '')::uuid))
    WITH CHECK (tenant_id = (SELECT nullif(current_setting('app.tenant_id', true), '')::uuid));

INSERT INTO pm.code_prefix (tenant_id, code, name, prefix, digits, created_by)
SELECT t.tenant_id, 'attendance_location', 'Lokasi Absen', 'MLN', 3, '00000000-0000-7000-8000-000000000000'
FROM (SELECT DISTINCT tenant_id FROM pm.code_prefix) t
WHERE NOT EXISTS (SELECT 1 FROM pm.code_prefix p WHERE p.tenant_id = t.tenant_id AND lower(p.code) = 'attendance_location');

DO $$ BEGIN
    IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'alir_pm_app') THEN
        GRANT SELECT, INSERT, UPDATE, DELETE ON pm.attendance_location TO alir_pm_app;
    END IF;
END $$;
