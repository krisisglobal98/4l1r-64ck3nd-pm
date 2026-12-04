DROP INDEX IF EXISTS pm.idx_employee_lifecycle;
DROP INDEX IF EXISTS pm.idx_employee_work_location;
ALTER TABLE pm.employee
    DROP CONSTRAINT IF EXISTS employee_preferred_name_check,
    DROP CONSTRAINT IF EXISTS employee_end_date_check,
    DROP CONSTRAINT IF EXISTS employee_lifecycle_active_check,
    DROP CONSTRAINT IF EXISTS employee_lifecycle_check,
    DROP CONSTRAINT IF EXISTS employee_work_location_fk,
    DROP COLUMN IF EXISTS end_date,
    DROP COLUMN IF EXISTS lifecycle_state,
    DROP COLUMN IF EXISTS work_location_id,
    DROP COLUMN IF EXISTS preferred_name;

DROP TABLE IF EXISTS pm.change_reason;
DROP TABLE IF EXISTS pm.work_location_building;
DROP TABLE IF EXISTS pm.work_location;
DELETE FROM pm.code_prefix WHERE lower(code) IN ('work_location', 'change_reason');
DELETE FROM pm.system_parameter WHERE param_key IN ('EMPLOYEE_SOURCE', 'EM_RETRO_DAYS', 'EM_CONTRACT_REMIND_DAYS', 'EM_SMALL_GROUP');
DELETE FROM pm.approval_setting WHERE doc_key IN ('em.registration', 'em.assignment', 'em.status', 'em.exit');

UPDATE pm.code_prefix SET name = 'Status Kepegawaian' WHERE lower(code) = 'employment_status';
ALTER TABLE pm.employment_status
    DROP CONSTRAINT IF EXISTS employment_status_category_permanent_check,
    DROP CONSTRAINT IF EXISTS employment_status_category_check,
    DROP COLUMN IF EXISTS requires_end_date,
    DROP COLUMN IF EXISTS category;
