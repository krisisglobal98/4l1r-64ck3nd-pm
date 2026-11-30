-- Kalender stage 5, Agenda Perusahaan: an agenda type says who may create its events (Auth role codes; none = every
-- calendar user) and whether an event of it published beyond its owner waits for approval (calendar.agenda approve).
ALTER TABLE pm.agenda_type
    ADD COLUMN creator_roles varchar(40)[] NOT NULL DEFAULT '{}',
    ADD COLUMN approval      varchar(10)   NOT NULL DEFAULT 'none',
    ADD CONSTRAINT agenda_type_approval_check CHECK (approval IN ('none', 'required'));

-- The seeded Town Hall and official company events wait for approval (only where a company has not changed them).
UPDATE pm.agenda_type SET approval = 'required' WHERE name IN ('Town Hall', 'Acara Resmi Perusahaan') AND version = 1;
