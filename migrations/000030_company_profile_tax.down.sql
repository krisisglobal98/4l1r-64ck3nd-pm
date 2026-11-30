ALTER TABLE pm.company_profile
    DROP CONSTRAINT company_profile_nitku_check,
    DROP COLUMN is_pkp, DROP COLUMN nitku, DROP COLUMN tax_address, DROP COLUMN signer_name, DROP COLUMN signer_title,
    DROP COLUMN signature, DROP COLUMN invoice_notes;
