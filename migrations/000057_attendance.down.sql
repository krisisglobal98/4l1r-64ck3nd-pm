DELETE FROM pm.code_prefix WHERE code IN ('work_pattern', 'attendance_code', 'leave_type');
DROP TABLE pm.leave_type;
DROP TABLE pm.attendance_code;
DROP TABLE pm.work_pattern;
ALTER TABLE pm.work_shift
    DROP COLUMN break_start,
    DROP COLUMN break_minutes,
    DROP COLUMN late_tolerance,
    DROP COLUMN early_tolerance,
    DROP COLUMN window_before,
    DROP COLUMN window_after;
