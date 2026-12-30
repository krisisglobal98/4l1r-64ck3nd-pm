-- Project Management, Tahap 6 (F18): the extra fields of a kind of project, which every item of its projects then has.
--   fields   [{key, name, kind: text | number | date | choice | yesno, options: []}] in order; key is given once and
--            stays when the name changes, so what was written in a field stays with it
ALTER TABLE pm.project_type
    ADD COLUMN fields jsonb NOT NULL DEFAULT '[]',
    ADD CONSTRAINT project_type_fields_check CHECK (jsonb_typeof(fields) = 'array');
