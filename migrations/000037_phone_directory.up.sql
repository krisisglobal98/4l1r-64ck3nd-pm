-- Phone Extension Tahap 1: the directory reads the register together with Karyawan, Posisi and Unit Organisasi.
-- A holder keeps the units they worked in when the extension was last saved (their active positions, definitive or
-- Plt), so that a transfer in Portal Master shows up as "Perlu ditinjau: pemegang pindah unit" instead of silently
-- moving the extension: the telephone stays on its desk.
ALTER TABLE pm.phone_extension_holder ADD COLUMN unit_ids uuid[] NOT NULL DEFAULT '{}';
COMMENT ON COLUMN pm.phone_extension_holder.unit_ids IS 'Units of the holder''s active positions when the extension was last saved';

UPDATE pm.phone_extension_holder h SET unit_ids = ARRAY(
    SELECT DISTINCT p.org_unit_id FROM pm.position p
    WHERE p.tenant_id = h.tenant_id AND NOT p.is_deleted AND p.is_active
      AND (p.holder_employee_id = h.employee_id OR p.acting_employee_id = h.employee_id));

-- The history shows who changed an extension by name (the username of the account at that moment).
ALTER TABLE pm.phone_extension_event ADD COLUMN actor_name varchar(150);
