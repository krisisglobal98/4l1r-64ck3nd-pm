-- Accounting foundation (Accounting & Finance concept v3, Phase 0): the books' structure in Portal Master.
--   coa_template / coa_template_account  Template COA (global): one standard chart per group or business type (K3);
--                                        a company applies it and keeps those accounts as the group fixed them
--   account (changed)                    control kind (subledger accounts never journaled by hand), cash-flow
--                                        category, template origin, dimension rules
--   legal_entity                         Badan Hukum: the PT that owns a set of books (K2), tied to a company unit
--   tax_registration                     Tempat Kegiatan Usaha: NPWP head office / NITKU branches of a legal entity
--   dimension / dimension_value          analytical dimensions, generic (K18): core Cost Center, Profit Center, Proyek;
--                                        a company adds its own (Estate > Afdeling > Blok, Aktivitas, ...)
--   account_determination                Penentuan Akun: which account a role of an accounting event posts to
--   tax_type, company_bank_account, charge_code get their default accounts.

-- Template COA (global): a standard chart of accounts, maintained by the platform administrator.
CREATE TABLE pm.coa_template (
    id                      uuid         NOT NULL DEFAULT pm.uuid_v7(),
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
    business_type           varchar(60)  NULL,  -- e.g. Perkebunan, Freight Forwarding, Distribusi
    CONSTRAINT coa_template_pkey PRIMARY KEY (id),
    CONSTRAINT coa_template_code_check CHECK (code ~ '^[A-Za-z0-9][A-Za-z0-9_-]*$'),
    CONSTRAINT coa_template_name_check CHECK (btrim(name) <> ''),
    CONSTRAINT coa_template_approval_level_check CHECK (approval_level_required IS NULL OR approval_level_required >= 1),
    CONSTRAINT coa_template_validity_check CHECK (valid_from IS NULL OR valid_to IS NULL OR valid_to >= valid_from),
    CONSTRAINT coa_template_delete_audit_check CHECK (is_deleted = (deleted_at IS NOT NULL) AND (NOT is_deleted OR deleted_by IS NOT NULL))
);
CREATE UNIQUE INDEX coa_template_code_ci ON pm.coa_template (lower(code));
CREATE INDEX idx_coa_template_active ON pm.coa_template (is_active, is_deleted);

-- Akun Template COA (global): the accounts of a template.
CREATE TABLE pm.coa_template_account (
    id                      uuid         NOT NULL DEFAULT pm.uuid_v7(),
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
    coa_template_id         uuid         NOT NULL,
    account_no              varchar(30)  NOT NULL,
    account_type            varchar(30)  NOT NULL,
    normal_balance          varchar(6)   NOT NULL,
    is_header               boolean      NOT NULL DEFAULT false,
    parent_account_no       varchar(30)  NULL,  -- the header above it, by number in the same template
    allow_detail            boolean      NOT NULL DEFAULT false,  -- a company may add its own detail accounts under this header
    control_kind            varchar(12)  NOT NULL DEFAULT 'none',
    cash_flow_category      varchar(12)  NOT NULL DEFAULT 'none',
    CONSTRAINT coa_template_account_pkey PRIMARY KEY (id),
    CONSTRAINT coa_template_account_code_check CHECK (code ~ '^[A-Za-z0-9][A-Za-z0-9_-]*$'),
    CONSTRAINT coa_template_account_name_check CHECK (btrim(name) <> ''),
    CONSTRAINT coa_template_account_approval_level_check CHECK (approval_level_required IS NULL OR approval_level_required >= 1),
    CONSTRAINT coa_template_account_validity_check CHECK (valid_from IS NULL OR valid_to IS NULL OR valid_to >= valid_from),
    CONSTRAINT coa_template_account_delete_audit_check CHECK (is_deleted = (deleted_at IS NOT NULL) AND (NOT is_deleted OR deleted_by IS NOT NULL)),
    CONSTRAINT coa_template_account_template_fk FOREIGN KEY (coa_template_id) REFERENCES pm.coa_template (id),
    CONSTRAINT coa_template_account_no_check CHECK (account_no ~ '^[0-9A-Za-z][0-9A-Za-z.\-]*$'),
    CONSTRAINT coa_template_account_type_check CHECK (account_type IN ('cash_bank', 'receivable', 'inventory', 'other_current_asset', 'fixed_asset', 'accumulated_depreciation', 'other_asset', 'payable', 'other_current_liability', 'long_term_liability', 'equity', 'revenue', 'cogs', 'expense', 'other_income', 'other_expense')),
    CONSTRAINT coa_template_account_balance_check CHECK (normal_balance IN ('debit', 'credit')),
    CONSTRAINT coa_template_account_control_check CHECK (control_kind IN ('none', 'receivable', 'payable', 'asset', 'inventory', 'bank')),
    CONSTRAINT coa_template_account_cashflow_check CHECK (cash_flow_category IN ('none', 'operating', 'investing', 'financing')),
    CONSTRAINT coa_template_account_detail_check CHECK (NOT allow_detail OR is_header)
);
CREATE UNIQUE INDEX coa_template_account_code_ci ON pm.coa_template_account (lower(code));
CREATE INDEX idx_coa_template_account_active ON pm.coa_template_account (is_active, is_deleted);
CREATE UNIQUE INDEX coa_template_account_no_live ON pm.coa_template_account (coa_template_id, lower(account_no)) WHERE NOT is_deleted;
CREATE INDEX idx_coa_template_account_template ON pm.coa_template_account (coa_template_id);

-- Bagan Akun: where an account came from (a template account: kept as the group fixed it), its subledger control
-- (receivable/payable/asset/inventory/bank: journaled only by the modules), its cash-flow category and whether the
-- company may add detail accounts under it (copied from the template).
ALTER TABLE pm.account
    ADD COLUMN coa_template_account_id uuid NULL REFERENCES pm.coa_template_account (id),
    ADD COLUMN control_kind varchar(12) NOT NULL DEFAULT 'none',
    ADD COLUMN cash_flow_category varchar(12) NOT NULL DEFAULT 'none',
    ADD COLUMN allow_detail boolean NOT NULL DEFAULT false;
ALTER TABLE pm.account ADD CONSTRAINT account_control_check CHECK (control_kind IN ('none', 'receivable', 'payable', 'asset', 'inventory', 'bank'));
ALTER TABLE pm.account ADD CONSTRAINT account_cashflow_check CHECK (cash_flow_category IN ('none', 'operating', 'investing', 'financing'));
CREATE UNIQUE INDEX account_template_live ON pm.account (tenant_id, coa_template_account_id) WHERE NOT is_deleted AND coa_template_account_id IS NOT NULL;

-- Badan Hukum: a PT with its own books (Accounting & Finance K2).
CREATE TABLE pm.legal_entity (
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
    org_unit_id             uuid         NOT NULL,  -- the company unit (level Perusahaan) of the organisation tree
    abbreviation            varchar(10)  NOT NULL,  -- {PT} in document numbers, e.g. GEX
    npwp                    char(16)     NULL,
    functional_currency_id  uuid         NOT NULL,
    fiscal_year_start_month smallint     NOT NULL DEFAULT 1,
    reporting_standard      varchar(16)  NOT NULL DEFAULT 'sak_ep',  -- sak_indonesia | sak_ep | sak_emkm (K11)
    book_start_date         date         NULL,  -- first day of the books in ALIR (K16)
    company_profile_id      uuid         NULL,  -- the profile its documents print
    CONSTRAINT legal_entity_pkey PRIMARY KEY (id),
    CONSTRAINT legal_entity_code_check CHECK (code ~ '^[A-Za-z0-9][A-Za-z0-9_-]*$'),
    CONSTRAINT legal_entity_name_check CHECK (btrim(name) <> ''),
    CONSTRAINT legal_entity_approval_level_check CHECK (approval_level_required IS NULL OR approval_level_required >= 1),
    CONSTRAINT legal_entity_validity_check CHECK (valid_from IS NULL OR valid_to IS NULL OR valid_to >= valid_from),
    CONSTRAINT legal_entity_delete_audit_check CHECK (is_deleted = (deleted_at IS NOT NULL) AND (NOT is_deleted OR deleted_by IS NOT NULL)),
    CONSTRAINT legal_entity_unit_fk FOREIGN KEY (org_unit_id) REFERENCES pm.org_unit (id),
    CONSTRAINT legal_entity_currency_fk FOREIGN KEY (functional_currency_id) REFERENCES pm.currency (id),
    CONSTRAINT legal_entity_profile_fk FOREIGN KEY (company_profile_id) REFERENCES pm.company_profile (id),
    CONSTRAINT legal_entity_abbr_check CHECK (abbreviation ~ '^[A-Z0-9][A-Z0-9-]*$'),
    CONSTRAINT legal_entity_npwp_check CHECK (npwp IS NULL OR npwp ~ '^[0-9]{16}$'),
    CONSTRAINT legal_entity_month_check CHECK (fiscal_year_start_month BETWEEN 1 AND 12),
    CONSTRAINT legal_entity_standard_check CHECK (reporting_standard IN ('sak_indonesia', 'sak_ep', 'sak_emkm'))
);
CREATE UNIQUE INDEX legal_entity_code_ci ON pm.legal_entity (tenant_id, lower(code));
CREATE INDEX idx_legal_entity_active ON pm.legal_entity (tenant_id, is_active, is_deleted);
CREATE UNIQUE INDEX legal_entity_unit_live ON pm.legal_entity (tenant_id, org_unit_id) WHERE NOT is_deleted;
CREATE UNIQUE INDEX legal_entity_abbr_live ON pm.legal_entity (tenant_id, abbreviation) WHERE NOT is_deleted;
ALTER TABLE pm.legal_entity ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON pm.legal_entity USING (tenant_id = (nullif(current_setting('app.tenant_id', true), ''))::uuid)
    WITH CHECK (tenant_id = (nullif(current_setting('app.tenant_id', true), ''))::uuid);

-- Tempat Kegiatan Usaha: the tax registrations (head office, branches) of a legal entity.
CREATE TABLE pm.tax_registration (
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
    legal_entity_id         uuid         NOT NULL,
    kind                    varchar(8)   NOT NULL,  -- pusat | cabang
    nitku                   char(22)     NULL,  -- ID TKU Coretax: NPWP 16 digits + 6 digits
    old_npwp                varchar(20)  NULL,  -- a branch NPWP of the old format, kept for reference
    address                 varchar(500) NULL,
    city                    varchar(100) NULL,
    is_pkp                  boolean      NOT NULL DEFAULT true,
    ppn_centralized         boolean      NOT NULL DEFAULT true,  -- PPN reported by the head office
    CONSTRAINT tax_registration_pkey PRIMARY KEY (id),
    CONSTRAINT tax_registration_code_check CHECK (code ~ '^[A-Za-z0-9][A-Za-z0-9_-]*$'),
    CONSTRAINT tax_registration_name_check CHECK (btrim(name) <> ''),
    CONSTRAINT tax_registration_approval_level_check CHECK (approval_level_required IS NULL OR approval_level_required >= 1),
    CONSTRAINT tax_registration_validity_check CHECK (valid_from IS NULL OR valid_to IS NULL OR valid_to >= valid_from),
    CONSTRAINT tax_registration_delete_audit_check CHECK (is_deleted = (deleted_at IS NOT NULL) AND (NOT is_deleted OR deleted_by IS NOT NULL)),
    CONSTRAINT tax_registration_entity_fk FOREIGN KEY (legal_entity_id) REFERENCES pm.legal_entity (id),
    CONSTRAINT tax_registration_kind_check CHECK (kind IN ('pusat', 'cabang')),
    CONSTRAINT tax_registration_nitku_check CHECK (nitku IS NULL OR nitku ~ '^[0-9]{22}$')
);
CREATE UNIQUE INDEX tax_registration_code_ci ON pm.tax_registration (tenant_id, lower(code));
CREATE INDEX idx_tax_registration_active ON pm.tax_registration (tenant_id, is_active, is_deleted);
CREATE UNIQUE INDEX tax_registration_head_live ON pm.tax_registration (tenant_id, legal_entity_id) WHERE NOT is_deleted AND kind = 'pusat';
CREATE UNIQUE INDEX tax_registration_nitku_live ON pm.tax_registration (tenant_id, nitku) WHERE NOT is_deleted AND nitku IS NOT NULL;
CREATE INDEX idx_tax_registration_entity ON pm.tax_registration (legal_entity_id);
ALTER TABLE pm.tax_registration ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON pm.tax_registration USING (tenant_id = (nullif(current_setting('app.tenant_id', true), ''))::uuid)
    WITH CHECK (tenant_id = (nullif(current_setting('app.tenant_id', true), ''))::uuid);

-- Dimensi: an analytical dimension of journal lines (generic; a plantation template is one use).
CREATE TABLE pm.dimension (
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
    alias                   varchar(20)  NOT NULL,  -- short key used by events and reports, e.g. CC, ESTATE
    kind                    varchar(8)   NOT NULL DEFAULT 'custom',  -- core | custom
    value_source            varchar(10)  NOT NULL DEFAULT 'list',  -- org_unit (units of the organisation) | list (own values)
    parent_dimension_id     uuid         NULL,  -- hierarchy: Blok under Afdeling under Estate
    sort_order              integer      NOT NULL DEFAULT 100,
    all_entities            boolean      NOT NULL DEFAULT true,
    CONSTRAINT dimension_pkey PRIMARY KEY (id),
    CONSTRAINT dimension_code_check CHECK (code ~ '^[A-Za-z0-9][A-Za-z0-9_-]*$'),
    CONSTRAINT dimension_name_check CHECK (btrim(name) <> ''),
    CONSTRAINT dimension_approval_level_check CHECK (approval_level_required IS NULL OR approval_level_required >= 1),
    CONSTRAINT dimension_validity_check CHECK (valid_from IS NULL OR valid_to IS NULL OR valid_to >= valid_from),
    CONSTRAINT dimension_delete_audit_check CHECK (is_deleted = (deleted_at IS NOT NULL) AND (NOT is_deleted OR deleted_by IS NOT NULL)),
    CONSTRAINT dimension_parent_fk FOREIGN KEY (parent_dimension_id) REFERENCES pm.dimension (id),
    CONSTRAINT dimension_alias_check CHECK (alias ~ '^[A-Z][A-Z0-9_]*$'),
    CONSTRAINT dimension_kind_check CHECK (kind IN ('core', 'custom')),
    CONSTRAINT dimension_source_check CHECK (value_source IN ('org_unit', 'list')),
    CONSTRAINT dimension_parent_source_check CHECK (parent_dimension_id IS NULL OR value_source = 'list')
);
CREATE UNIQUE INDEX dimension_code_ci ON pm.dimension (tenant_id, lower(code));
CREATE INDEX idx_dimension_active ON pm.dimension (tenant_id, is_active, is_deleted);
CREATE UNIQUE INDEX dimension_alias_live ON pm.dimension (tenant_id, alias) WHERE NOT is_deleted;
ALTER TABLE pm.dimension ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON pm.dimension USING (tenant_id = (nullif(current_setting('app.tenant_id', true), ''))::uuid)
    WITH CHECK (tenant_id = (nullif(current_setting('app.tenant_id', true), ''))::uuid);

-- The legal entities a dimension is used by, when it is not used by all of them.
CREATE TABLE pm.dimension_entity (
    tenant_id uuid NOT NULL DEFAULT (nullif(current_setting('app.tenant_id', true), ''))::uuid,
    dimension_id uuid NOT NULL REFERENCES pm.dimension (id) ON DELETE CASCADE,
    legal_entity_id uuid NOT NULL REFERENCES pm.legal_entity (id),
    CONSTRAINT dimension_entity_pkey PRIMARY KEY (dimension_id, legal_entity_id)
);
ALTER TABLE pm.dimension_entity ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON pm.dimension_entity USING (tenant_id = (nullif(current_setting('app.tenant_id', true), ''))::uuid)
    WITH CHECK (tenant_id = (nullif(current_setting('app.tenant_id', true), ''))::uuid);

-- Nilai Dimensi: the values of a dimension (blocks, projects, activities, ...).
CREATE TABLE pm.dimension_value (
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
    dimension_id            uuid         NOT NULL,
    parent_value_id         uuid         NULL,  -- a value of the parent dimension
    attributes              jsonb        NOT NULL DEFAULT '{}',  -- e.g. {"status": "TBM", "luas_ha": "24.5"}
    CONSTRAINT dimension_value_pkey PRIMARY KEY (id),
    CONSTRAINT dimension_value_code_check CHECK (code ~ '^[A-Za-z0-9][A-Za-z0-9_-]*$'),
    CONSTRAINT dimension_value_name_check CHECK (btrim(name) <> ''),
    CONSTRAINT dimension_value_approval_level_check CHECK (approval_level_required IS NULL OR approval_level_required >= 1),
    CONSTRAINT dimension_value_validity_check CHECK (valid_from IS NULL OR valid_to IS NULL OR valid_to >= valid_from),
    CONSTRAINT dimension_value_delete_audit_check CHECK (is_deleted = (deleted_at IS NOT NULL) AND (NOT is_deleted OR deleted_by IS NOT NULL)),
    CONSTRAINT dimension_value_dimension_fk FOREIGN KEY (dimension_id) REFERENCES pm.dimension (id),
    CONSTRAINT dimension_value_parent_fk FOREIGN KEY (parent_value_id) REFERENCES pm.dimension_value (id),
    CONSTRAINT dimension_value_attributes_check CHECK (jsonb_typeof(attributes) = 'object')
);
CREATE UNIQUE INDEX dimension_value_code_ci ON pm.dimension_value (tenant_id, lower(code));
CREATE INDEX idx_dimension_value_active ON pm.dimension_value (tenant_id, is_active, is_deleted);
CREATE UNIQUE INDEX dimension_value_name_live ON pm.dimension_value (tenant_id, dimension_id, lower(btrim(name))) WHERE NOT is_deleted;
CREATE INDEX idx_dimension_value_dimension ON pm.dimension_value (dimension_id);
CREATE INDEX idx_dimension_value_parent ON pm.dimension_value (parent_value_id);
ALTER TABLE pm.dimension_value ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON pm.dimension_value USING (tenant_id = (nullif(current_setting('app.tenant_id', true), ''))::uuid)
    WITH CHECK (tenant_id = (nullif(current_setting('app.tenant_id', true), ''))::uuid);

-- Aturan dimensi akun: a dimension a journal line on the account must carry (required) or must not (forbidden);
-- any other dimension is optional.
CREATE TABLE pm.account_dimension (
    tenant_id uuid NOT NULL DEFAULT (nullif(current_setting('app.tenant_id', true), ''))::uuid,
    account_id uuid NOT NULL REFERENCES pm.account (id) ON DELETE CASCADE,
    dimension_id uuid NOT NULL REFERENCES pm.dimension (id),
    rule varchar(10) NOT NULL,
    CONSTRAINT account_dimension_pkey PRIMARY KEY (account_id, dimension_id),
    CONSTRAINT account_dimension_rule_check CHECK (rule IN ('required', 'forbidden'))
);
ALTER TABLE pm.account_dimension ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON pm.account_dimension USING (tenant_id = (nullif(current_setting('app.tenant_id', true), ''))::uuid)
    WITH CHECK (tenant_id = (nullif(current_setting('app.tenant_id', true), ''))::uuid);

-- Penentuan Akun: the account an event role posts to; the most specific live rule wins (Accounting service).
CREATE TABLE pm.account_determination (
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
    source_module           varchar(40)  NULL,  -- e.g. ff; NULL: every module
    doc_type                varchar(40)  NULL,  -- e.g. invoice; NULL: every document of the module
    account_role            varchar(30)  NOT NULL,
    legal_entity_id         uuid         NULL,
    currency_id             uuid         NULL,
    charge_group            varchar(20)  NULL,  -- a Kode Biaya group, e.g. freight
    account_id              uuid         NOT NULL,
    CONSTRAINT account_determination_pkey PRIMARY KEY (id),
    CONSTRAINT account_determination_code_check CHECK (code ~ '^[A-Za-z0-9][A-Za-z0-9_-]*$'),
    CONSTRAINT account_determination_name_check CHECK (btrim(name) <> ''),
    CONSTRAINT account_determination_approval_level_check CHECK (approval_level_required IS NULL OR approval_level_required >= 1),
    CONSTRAINT account_determination_validity_check CHECK (valid_from IS NULL OR valid_to IS NULL OR valid_to >= valid_from),
    CONSTRAINT account_determination_delete_audit_check CHECK (is_deleted = (deleted_at IS NOT NULL) AND (NOT is_deleted OR deleted_by IS NOT NULL)),
    CONSTRAINT account_determination_role_check CHECK (account_role IN ('RECEIVABLE', 'PAYABLE', 'REVENUE', 'COST', 'EXPENSE', 'OUTPUT_VAT', 'INPUT_VAT', 'WHT_PAYABLE', 'WHT_PREPAID', 'BANK', 'BANK_FEE', 'CUSTOMER_DEPOSIT', 'VENDOR_ADVANCE', 'PASS_THROUGH', 'FX_GAIN', 'FX_LOSS', 'ROUNDING', 'SALARY_PAYABLE', 'INVENTORY', 'GRNI', 'RETAINED_EARNINGS', 'CURRENT_EARNINGS', 'OPENING_EQUITY')),
    CONSTRAINT account_determination_source_check CHECK (source_module IS NULL OR source_module ~ '^[a-z][a-z0-9-]*$'),
    CONSTRAINT account_determination_doc_check CHECK (doc_type IS NULL OR doc_type ~ '^[a-z][a-z0-9_-]*$'),
    CONSTRAINT account_determination_entity_fk FOREIGN KEY (legal_entity_id) REFERENCES pm.legal_entity (id),
    CONSTRAINT account_determination_currency_fk FOREIGN KEY (currency_id) REFERENCES pm.currency (id),
    CONSTRAINT account_determination_account_fk FOREIGN KEY (account_id) REFERENCES pm.account (id)
);
CREATE UNIQUE INDEX account_determination_code_ci ON pm.account_determination (tenant_id, lower(code));
CREATE INDEX idx_account_determination_active ON pm.account_determination (tenant_id, is_active, is_deleted);
CREATE UNIQUE INDEX account_determination_rule_live ON pm.account_determination (tenant_id, account_role, coalesce(source_module, ''), coalesce(doc_type, ''), coalesce(legal_entity_id, '00000000-0000-0000-0000-000000000000'::uuid), coalesce(currency_id, '00000000-0000-0000-0000-000000000000'::uuid), coalesce(charge_group, '')) WHERE NOT is_deleted;
ALTER TABLE pm.account_determination ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON pm.account_determination USING (tenant_id = (nullif(current_setting('app.tenant_id', true), ''))::uuid)
    WITH CHECK (tenant_id = (nullif(current_setting('app.tenant_id', true), ''))::uuid);

-- Default accounts on the masters events point to (the Penentuan Akun rules come first when one matches).
ALTER TABLE pm.tax_type
    ADD COLUMN output_vat_account_id uuid NULL REFERENCES pm.account (id),
    ADD COLUMN input_vat_account_id uuid NULL REFERENCES pm.account (id),
    ADD COLUMN wht_payable_account_id uuid NULL REFERENCES pm.account (id),
    ADD COLUMN wht_prepaid_account_id uuid NULL REFERENCES pm.account (id);
ALTER TABLE pm.company_bank_account ADD COLUMN gl_account_id uuid NULL REFERENCES pm.account (id);

DO $$ BEGIN
    IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'alir_pm_app') THEN
        GRANT SELECT, INSERT, UPDATE, DELETE ON pm.coa_template, pm.coa_template_account, pm.legal_entity, pm.tax_registration,
            pm.dimension, pm.dimension_entity, pm.dimension_value, pm.account_dimension, pm.account_determination TO alir_pm_app;
    END IF;
END $$;
