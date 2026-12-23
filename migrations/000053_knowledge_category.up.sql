-- e-Knowledge (ALIR_KNOWLEDGE_SERVICE keeps the documents and FAQ): its master here.
--   Kategori Pengetahuan (pm.knowledge_category, menu pm.knowledgeCategory): how the help centre groups its content —
--   FAQ, user guides, SOP, policies, training material — optionally tied to one module (its Beranda application id),
--   in the order the help centre shows them.
-- A global master: one content item may be shown to several companies, so every company reads the same categories;
-- only a platform admin changes them (a company's admin writes content, not categories).

CREATE TABLE pm.knowledge_category (
    id                      uuid         NOT NULL DEFAULT pm.uuid_v7(),
    code                    varchar(40)  NOT NULL,
    name                    varchar(150) NOT NULL,
    description             varchar(500) NULL,
    module_key              varchar(40)  NULL,               -- the Beranda application the category is about (null: general)
    sort_order              smallint     NOT NULL DEFAULT 0, -- smaller first, then by name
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
    CONSTRAINT knowledge_category_pkey PRIMARY KEY (id),
    CONSTRAINT knowledge_category_code_check CHECK (code ~ '^[A-Za-z0-9][A-Za-z0-9_-]*$'),
    CONSTRAINT knowledge_category_name_check CHECK (btrim(name) <> ''),
    CONSTRAINT knowledge_category_module_check CHECK (module_key IS NULL OR module_key ~ '^[a-z][a-z0-9-]*$'),
    CONSTRAINT knowledge_category_sort_check CHECK (sort_order BETWEEN 0 AND 999),
    CONSTRAINT knowledge_category_approval_level_check CHECK (approval_level_required IS NULL OR approval_level_required >= 1),
    CONSTRAINT knowledge_category_validity_check CHECK (valid_from IS NULL OR valid_to IS NULL OR valid_to >= valid_from),
    CONSTRAINT knowledge_category_delete_audit_check CHECK (is_deleted = (deleted_at IS NOT NULL) AND (NOT is_deleted OR deleted_by IS NOT NULL))
);
CREATE UNIQUE INDEX knowledge_category_code_ci ON pm.knowledge_category (lower(code));
CREATE UNIQUE INDEX knowledge_category_name_live ON pm.knowledge_category (lower(name)) WHERE NOT is_deleted;
CREATE INDEX idx_knowledge_category_active ON pm.knowledge_category (is_active, is_deleted);

-- The categories every installation starts with (the platform admin renames, reorders or adds).
INSERT INTO pm.knowledge_category (code, name, description, module_key, sort_order, created_by) VALUES
    ('MKG001', 'Pertanyaan Umum (FAQ)', 'Pertanyaan yang sering diajukan tentang pemakaian ALIR.', NULL, 10, '00000000-0000-7000-8000-000000000000'),
    ('MKG002', 'Panduan Pengguna', 'Langkah memakai menu dan halaman ALIR.', NULL, 20, '00000000-0000-7000-8000-000000000000'),
    ('MKG003', 'SOP', 'Prosedur kerja standar perusahaan.', NULL, 30, '00000000-0000-7000-8000-000000000000'),
    ('MKG004', 'Kebijakan Perusahaan', 'Kebijakan dan peraturan yang berlaku.', NULL, 40, '00000000-0000-7000-8000-000000000000'),
    ('MKG005', 'Materi Pelatihan', 'Bahan pelatihan dan pengenalan.', NULL, 50, '00000000-0000-7000-8000-000000000000');

DO $$ BEGIN
    IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'alir_pm_app') THEN
        GRANT SELECT, INSERT, UPDATE, DELETE ON pm.knowledge_category TO alir_pm_app;
    END IF;
END $$;
