DELETE FROM pm.code_prefix WHERE code IN ('employee_service_type', 'employee_service_team');
DELETE FROM pm.doc_numbering WHERE doc_type IN ('ESS.SKK', 'ESS.SKP');
DROP TABLE pm.employee_service_team;
DROP TABLE pm.employee_service_type;
