DELETE FROM pm.code_prefix WHERE code IN ('project_type', 'project_status', 'project_template');
DROP TABLE pm.project_type;
DROP TABLE pm.project_template;
DROP TABLE pm.project_status;
