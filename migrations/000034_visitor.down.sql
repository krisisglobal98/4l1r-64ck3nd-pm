DELETE FROM pm.doc_numbering WHERE scope = 'building';
ALTER TABLE pm.doc_numbering DROP CONSTRAINT doc_numbering_scope_check;
ALTER TABLE pm.doc_numbering ADD CONSTRAINT doc_numbering_scope_check CHECK (scope IN ('global', 'company', 'unit', 'port', 'class'));
DELETE FROM pm.doc_numbering WHERE doc_type = 'VIS.VISIT';

DROP TABLE pm.unit_receiver_member;
DROP TABLE pm.unit_receiver;
DROP TABLE pm.reception_post_officer;
DROP TABLE pm.reception_post;
DROP TABLE pm.visit_purpose_type;
DROP TABLE pm.visit_purpose;
DROP TABLE pm.visitor_type;

DELETE FROM pm.code_prefix WHERE code IN ('visitor_type', 'visit_purpose', 'reception_post', 'unit_receiver');
