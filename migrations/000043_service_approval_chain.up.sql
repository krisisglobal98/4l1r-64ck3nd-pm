-- Employee Self Service: tiered approval of a service (Jenis Layanan Karyawan.approval = chain). approval_steps is the
-- ordered chain, from supervisor (atasan langsung), supervisor2 (atasan dari atasan) and hr_manager (HR Manager, after
-- HR has done the work); the supervisors decide before HR works the request.
ALTER TABLE pm.employee_service_type ADD COLUMN approval_steps varchar(20)[] NOT NULL DEFAULT '{}';
ALTER TABLE pm.employee_service_type DROP CONSTRAINT employee_service_type_approval_check;
ALTER TABLE pm.employee_service_type ADD CONSTRAINT employee_service_type_approval_check CHECK (
    approval IN ('none', 'supervisor', 'manager', 'chain') AND (owner = 'hr' OR approval = 'none')
    AND ((approval = 'chain') = (cardinality(approval_steps) > 0))
    AND approval_steps <@ ARRAY['supervisor', 'supervisor2', 'hr_manager']::varchar[]);
