DELETE FROM pm.code_prefix WHERE code IN ('ticket_category', 'ticket_priority', 'ticket_team', 'ticket_resolution');
DELETE FROM pm.doc_numbering WHERE doc_type = 'TKT.TICKET';
DELETE FROM pm.form_setting WHERE form_key = 'ticket.create';
DROP TABLE pm.ticket_resolution;
DROP TABLE pm.ticket_team;
DROP TABLE pm.ticket_priority;
DROP TABLE pm.ticket_category;
