-- Data lama: a master record kept as an old system wrote it (a migration from MRPOS/LKT), so migrated transactions
-- show it unchanged. One table for every master (master_table names it, record_id points to its row):
--   status            pending   not decided yet: still chosen in new data, with a warning naming the replacement
--                     accepted  the company takes it as a normal record (the mark stays for history)
--                     replaced  new data may not choose it; old data keeps showing it, pointing to replacement_id
--   replacement_id    the record of the same master new data should use (required when replaced)
--   source            where it came from (MRPOS), source_ref what it was there (UnitParty ID 7, kode CS-01527)
--   note              the explanation users read
CREATE TABLE pm.legacy_mark (
    id             uuid          NOT NULL DEFAULT pm.uuid_v7(),
    tenant_id      uuid          NOT NULL DEFAULT (nullif(current_setting('app.tenant_id', true), ''))::uuid,
    master_table   varchar(60)   NOT NULL,
    record_id      uuid          NOT NULL,
    status         varchar(10)   NOT NULL DEFAULT 'pending',
    replacement_id uuid          NULL,
    source         varchar(60)   NULL,
    source_ref     varchar(200)  NULL,
    note           varchar(500)  NULL,
    created_at     timestamptz   NOT NULL DEFAULT now(),
    created_by     uuid          NOT NULL,
    updated_at     timestamptz   NULL,
    updated_by     uuid          NULL,
    version        integer       NOT NULL DEFAULT 1,
    CONSTRAINT legacy_mark_pkey PRIMARY KEY (id),
    CONSTRAINT legacy_mark_table_check CHECK (master_table ~ '^[a-z][a-z0-9_]*$'),
    CONSTRAINT legacy_mark_status_check CHECK (status IN ('pending', 'accepted', 'replaced')),
    CONSTRAINT legacy_mark_replaced_check CHECK (status <> 'replaced' OR replacement_id IS NOT NULL),
    CONSTRAINT legacy_mark_self_check CHECK (replacement_id IS NULL OR replacement_id <> record_id)
);
CREATE UNIQUE INDEX legacy_mark_record ON pm.legacy_mark (tenant_id, master_table, record_id);
CREATE INDEX idx_legacy_mark_table ON pm.legacy_mark (tenant_id, master_table, status);

ALTER TABLE pm.legacy_mark ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON pm.legacy_mark USING (tenant_id = (nullif(current_setting('app.tenant_id', true), ''))::uuid)
    WITH CHECK (tenant_id = (nullif(current_setting('app.tenant_id', true), ''))::uuid);

DO $$ BEGIN
    IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'alir_pm_app') THEN
        GRANT SELECT, INSERT, UPDATE, DELETE ON pm.legacy_mark TO alir_pm_app;
    END IF;
END $$;
