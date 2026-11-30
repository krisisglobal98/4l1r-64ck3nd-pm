-- Profil Perusahaan, tax and invoice identity: PKP status, NITKU (Coretax ID TKU: NPWP + 6 digits), the tax address
-- when it differs from the mailing one, who signs invoices (name, title, an image of signature and stamp), and the
-- notes printed at the foot of invoices (none: the standard lines).
ALTER TABLE pm.company_profile
    ADD COLUMN is_pkp        boolean       NOT NULL DEFAULT false,
    ADD COLUMN nitku         char(22)      NULL,
    ADD COLUMN tax_address   varchar(500)  NULL,
    ADD COLUMN signer_name   varchar(100)  NULL,
    ADD COLUMN signer_title  varchar(100)  NULL,
    ADD COLUMN signature     text          NULL,          -- data URL (PNG, JPEG, SVG or WebP), at most ~400 KB
    ADD COLUMN invoice_notes varchar(1000) NULL,
    ADD CONSTRAINT company_profile_nitku_check CHECK (nitku IS NULL OR nitku ~ '^[0-9]{22}$');
