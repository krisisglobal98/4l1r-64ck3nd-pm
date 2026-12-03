-- Phone Extension Tahap 6–7: the telephone system's own list, uploaded from its export (CSV or Excel), compared with the
-- register. Nothing is written to the PBX and nothing in the register changes by itself: a difference becomes a review
-- item ("Perlu ditinjau"). A registration status in the file (registered / unregistered) shows on the extension's card
-- with the file's date, and only while the file is recent (PHONE_PBX_STATUS_DAYS).
CREATE TABLE pm.phone_pbx_upload (
    id               uuid         NOT NULL DEFAULT pm.uuid_v7(),
    tenant_id        uuid         NOT NULL DEFAULT (nullif(current_setting('app.tenant_id', true), ''))::uuid,
    phone_system_id  uuid         NOT NULL REFERENCES pm.phone_system (id),
    file_name        varchar(200) NOT NULL,
    row_count        integer      NOT NULL,
    uploaded_at      timestamptz  NOT NULL DEFAULT now(),
    uploaded_by      uuid         NOT NULL,
    uploaded_name    varchar(150) NULL,
    CONSTRAINT phone_pbx_upload_pkey PRIMARY KEY (id)
);
CREATE INDEX idx_phone_pbx_upload_system ON pm.phone_pbx_upload (tenant_id, phone_system_id, uploaded_at DESC);

CREATE TABLE pm.phone_pbx_entry (
    tenant_id   uuid         NOT NULL DEFAULT (nullif(current_setting('app.tenant_id', true), ''))::uuid,
    upload_id   uuid         NOT NULL REFERENCES pm.phone_pbx_upload (id) ON DELETE CASCADE,
    number      varchar(8)   NOT NULL,
    pbx_name    varchar(150) NULL,
    device      varchar(100) NULL,
    reg_status  varchar(16)  NULL,
    CONSTRAINT phone_pbx_entry_pkey PRIMARY KEY (upload_id, number),
    CONSTRAINT phone_pbx_entry_status_ck CHECK (reg_status IS NULL OR reg_status IN ('registered', 'unregistered'))
);

DO $$
DECLARE t text;
BEGIN
    FOREACH t IN ARRAY ARRAY['phone_pbx_upload', 'phone_pbx_entry'] LOOP
        EXECUTE format('ALTER TABLE pm.%I ENABLE ROW LEVEL SECURITY', t);
        EXECUTE format('CREATE POLICY tenant_isolation ON pm.%I USING (tenant_id = (nullif(current_setting(''app.tenant_id'', true), ''''))::uuid)
            WITH CHECK (tenant_id = (nullif(current_setting(''app.tenant_id'', true), ''''))::uuid)', t);
    END LOOP;
END $$;
