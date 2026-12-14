-- Accounting Phase 2 (Kas & Bank), Portal Master part:
--   bank_statement_profile   Profil Mutasi Bank: how a bank's statement file is read (csv, xlsx, MT940), no code per bank
--   company_bank_account     kind bank | cash (a petty cash box: no bank, no account number), petty cash ceiling,
--                            statement profile; one Kas & Bank GL account per account (checked on save, decision P2)

CREATE TABLE pm.bank_statement_profile (
    id                      uuid         NOT NULL DEFAULT pm.uuid_v7(),
    tenant_id               uuid         NOT NULL DEFAULT (nullif(current_setting('app.tenant_id', true), ''))::uuid,
    code                    varchar(40)  NOT NULL,
    name                    varchar(150) NOT NULL,
    description             varchar(500) NULL,
    is_active               boolean      NOT NULL DEFAULT true,
    is_deleted              boolean      NOT NULL DEFAULT false,
    state                   varchar(20)  NULL,
    status                  varchar(20)  NULL,
    remark                  varchar(500) NULL,
    approval_level_required integer      NULL,
    approved_at             timestamptz  NULL,
    approved_by             uuid         NULL,
    valid_from              date         NULL,
    valid_to                date         NULL,
    created_at              timestamptz  NOT NULL DEFAULT now(),
    created_by              uuid         NOT NULL,
    updated_at              timestamptz  NULL,
    updated_by              uuid         NULL,
    deleted_at              timestamptz  NULL,
    deleted_by              uuid         NULL,
    version                 integer      NOT NULL DEFAULT 1,
    bank_id                 uuid         NULL,
    file_format             varchar(8)   NOT NULL,  -- csv | xlsx | mt940
    csv_delimiter           varchar(4)   NULL,      -- , ; tab; empty = guessed from the header line
    header_marker           varchar(100) NULL,      -- text of a column title: the table starts at that row
    col_date                varchar(100) NULL,      -- column titles (as the file writes them)
    col_description         varchar(100) NULL,
    col_reference           varchar(100) NULL,
    col_debit               varchar(100) NULL,
    col_credit              varchar(100) NULL,
    col_amount              varchar(100) NULL,      -- one signed amount column, or amount + direction column
    col_direction           varchar(100) NULL,
    debit_marker            varchar(10)  NULL,      -- the direction column's text for money out (e.g. D, DB)
    col_balance             varchar(100) NULL,
    date_formats            varchar(200) NULL,      -- patterns tried in order, separated by ; (dd/MM/yyyy HH:mm:ss, ...)
    thousand_separator      varchar(4)   NULL,      -- , . space; empty = none
    decimal_separator       varchar(1)   NOT NULL DEFAULT '.',
    ignore_prefixes         varchar(300) NULL,      -- descriptions starting with one of these (; separated) are skipped
    is_assumption           boolean      NOT NULL DEFAULT false,  -- a draft not yet checked against a real file
    CONSTRAINT bank_statement_profile_pkey PRIMARY KEY (id),
    CONSTRAINT bank_statement_profile_code_check CHECK (code ~ '^[A-Za-z0-9][A-Za-z0-9_-]*$'),
    CONSTRAINT bank_statement_profile_name_check CHECK (btrim(name) <> ''),
    CONSTRAINT bank_statement_profile_approval_level_check CHECK (approval_level_required IS NULL OR approval_level_required >= 1),
    CONSTRAINT bank_statement_profile_validity_check CHECK (valid_from IS NULL OR valid_to IS NULL OR valid_to >= valid_from),
    CONSTRAINT bank_statement_profile_delete_audit_check CHECK (is_deleted = (deleted_at IS NOT NULL) AND (NOT is_deleted OR deleted_by IS NOT NULL)),
    CONSTRAINT bank_statement_profile_bank_fk FOREIGN KEY (bank_id) REFERENCES pm.bank (id),
    CONSTRAINT bank_statement_profile_format_check CHECK (file_format IN ('csv', 'xlsx', 'mt940')),
    CONSTRAINT bank_statement_profile_decimal_check CHECK (decimal_separator IN ('.', ','))
);
CREATE UNIQUE INDEX bank_statement_profile_code_ci ON pm.bank_statement_profile (tenant_id, lower(code));
CREATE UNIQUE INDEX bank_statement_profile_name_live ON pm.bank_statement_profile (tenant_id, lower(name)) WHERE NOT is_deleted;
CREATE INDEX idx_bank_statement_profile_active ON pm.bank_statement_profile (tenant_id, is_active, is_deleted);
ALTER TABLE pm.bank_statement_profile ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON pm.bank_statement_profile USING (tenant_id = (nullif(current_setting('app.tenant_id', true), ''))::uuid)
    WITH CHECK (tenant_id = (nullif(current_setting('app.tenant_id', true), ''))::uuid);

ALTER TABLE pm.company_bank_account
    ADD COLUMN kind varchar(8) NOT NULL DEFAULT 'bank',
    ADD COLUMN cash_ceiling numeric(18, 2) NULL,
    ADD COLUMN statement_profile_id uuid NULL REFERENCES pm.bank_statement_profile (id),
    ALTER COLUMN bank_id DROP NOT NULL,
    ALTER COLUMN account_number DROP NOT NULL,
    ADD CONSTRAINT company_bank_account_kind_check CHECK (kind IN ('bank', 'cash')),
    ADD CONSTRAINT company_bank_account_bank_check CHECK (kind = 'cash' OR (bank_id IS NOT NULL AND account_number IS NOT NULL)),
    ADD CONSTRAINT company_bank_account_ceiling_check CHECK (cash_ceiling IS NULL OR (kind = 'cash' AND cash_ceiling > 0));

DO $$ BEGIN
    IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'alir_pm_app') THEN
        GRANT SELECT, INSERT, UPDATE, DELETE ON pm.bank_statement_profile TO alir_pm_app;
    END IF;
END $$;
