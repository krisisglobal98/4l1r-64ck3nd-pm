DELETE FROM pm.code_prefix WHERE lower(code) IN ('holiday', 'work_calendar', 'agenda_type');
DROP TABLE pm.agenda_type;
DROP TABLE pm.work_calendar;
DROP TABLE pm.holiday;
