DELETE FROM pm.doc_numbering WHERE scope = 'class';
ALTER TABLE pm.doc_numbering DROP CONSTRAINT doc_numbering_scope_check;
ALTER TABLE pm.doc_numbering ADD CONSTRAINT doc_numbering_scope_check CHECK (scope IN ('global', 'company', 'unit', 'port'));
DELETE FROM pm.code_prefix WHERE code IN ('retention_schedule', 'security_level', 'protection_category', 'archive_class');
DROP TABLE pm.archive_class;
DROP TABLE pm.protection_category;
DROP TABLE pm.security_level;
DROP TABLE pm.retention_schedule;
