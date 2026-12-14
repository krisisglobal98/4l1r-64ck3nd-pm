DELETE FROM pm.company_bank_account WHERE kind = 'cash';
ALTER TABLE pm.company_bank_account
    DROP CONSTRAINT company_bank_account_ceiling_check,
    DROP CONSTRAINT company_bank_account_bank_check,
    DROP CONSTRAINT company_bank_account_kind_check,
    ALTER COLUMN account_number SET NOT NULL,
    ALTER COLUMN bank_id SET NOT NULL,
    DROP COLUMN statement_profile_id,
    DROP COLUMN cash_ceiling,
    DROP COLUMN kind;
DROP TABLE pm.bank_statement_profile;
DELETE FROM pm.code_prefix WHERE code = 'bank_statement_profile';
DELETE FROM pm.doc_numbering WHERE doc_type IN ('ACCT.CR', 'ACCT.CP', 'ACCT.CT');
