-- Pengaturan Persetujuan: per tenant, how each document of a module is finalized — final (Langsung final: saved is
-- final, no draft, no approval), draft (Draft lalu final: finalized by its maker, no approval), approval (Persetujuan
-- sederhana: submitted, approved by a holder of the approve right; the default), tiered (Berjenjang: the approval
-- engine with Aturan Approval / Approval Custom / Delegasi; not available yet). A row exists only where the tenant
-- departs from the default; the documents are fixed in the service (approvalsetting.Docs).
CREATE TABLE pm.approval_setting (
    id                      uuid         NOT NULL DEFAULT pm.uuid_v7(),
    tenant_id               uuid         NOT NULL DEFAULT (nullif(current_setting('app.tenant_id', true), ''))::uuid,
    doc_key                 varchar(60)  NOT NULL,
    mode                    varchar(10)  NOT NULL,
    updated_at              timestamptz  NOT NULL DEFAULT now(),
    updated_by              uuid         NOT NULL,
    CONSTRAINT approval_setting_pkey PRIMARY KEY (id),
    CONSTRAINT approval_setting_unique UNIQUE (tenant_id, doc_key),
    CONSTRAINT approval_setting_mode_check CHECK (mode IN ('final', 'draft', 'approval', 'tiered'))
);
ALTER TABLE pm.approval_setting ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON pm.approval_setting USING (tenant_id = (nullif(current_setting('app.tenant_id', true), ''))::uuid)
    WITH CHECK (tenant_id = (nullif(current_setting('app.tenant_id', true), ''))::uuid);
