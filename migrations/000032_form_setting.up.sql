-- Pengaturan Form: per tenant, which fields of a module's form show, are required or hidden (Tampil / Wajib /
-- Sembunyi). The forms and their fields are fixed in the service (formsetting.Forms); a row exists only where the
-- tenant departs from the default. Core fields (e.g. the job's date, ports and customer) cannot be changed.
CREATE TABLE pm.form_setting (
    id                      uuid         NOT NULL DEFAULT pm.uuid_v7(),
    tenant_id               uuid         NOT NULL DEFAULT (nullif(current_setting('app.tenant_id', true), ''))::uuid,
    form_key                varchar(60)  NOT NULL,
    field_key               varchar(60)  NOT NULL,
    mode                    varchar(10)  NOT NULL,
    updated_at              timestamptz  NOT NULL DEFAULT now(),
    updated_by              uuid         NOT NULL,
    CONSTRAINT form_setting_pkey PRIMARY KEY (id),
    CONSTRAINT form_setting_unique UNIQUE (tenant_id, form_key, field_key),
    CONSTRAINT form_setting_mode_check CHECK (mode IN ('show', 'required', 'hidden'))
);
ALTER TABLE pm.form_setting ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON pm.form_setting USING (tenant_id = (nullif(current_setting('app.tenant_id', true), ''))::uuid)
    WITH CHECK (tenant_id = (nullif(current_setting('app.tenant_id', true), ''))::uuid);
