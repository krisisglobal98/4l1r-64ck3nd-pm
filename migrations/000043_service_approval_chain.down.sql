UPDATE pm.employee_service_type SET approval = 'supervisor' WHERE approval = 'chain';
ALTER TABLE pm.employee_service_type DROP CONSTRAINT employee_service_type_approval_check;
ALTER TABLE pm.employee_service_type DROP COLUMN approval_steps;
ALTER TABLE pm.employee_service_type ADD CONSTRAINT employee_service_type_approval_check CHECK (approval IN ('none', 'supervisor', 'manager') AND (owner = 'hr' OR approval = 'none'));
