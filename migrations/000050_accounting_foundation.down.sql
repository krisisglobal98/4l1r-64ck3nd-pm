ALTER TABLE pm.company_bank_account DROP COLUMN IF EXISTS gl_account_id;
ALTER TABLE pm.tax_type DROP COLUMN IF EXISTS output_vat_account_id, DROP COLUMN IF EXISTS input_vat_account_id,
    DROP COLUMN IF EXISTS wht_payable_account_id, DROP COLUMN IF EXISTS wht_prepaid_account_id;
DROP TABLE IF EXISTS pm.account_determination;
DROP TABLE IF EXISTS pm.account_dimension;
DROP TABLE IF EXISTS pm.dimension_value;
DROP TABLE IF EXISTS pm.dimension_entity;
DROP TABLE IF EXISTS pm.dimension;
DROP TABLE IF EXISTS pm.tax_registration;
DROP TABLE IF EXISTS pm.legal_entity;
DROP INDEX IF EXISTS pm.account_template_live;
ALTER TABLE pm.account DROP COLUMN IF EXISTS coa_template_account_id, DROP COLUMN IF EXISTS control_kind,
    DROP COLUMN IF EXISTS cash_flow_category, DROP COLUMN IF EXISTS allow_detail;
DROP TABLE IF EXISTS pm.coa_template_account;
DROP TABLE IF EXISTS pm.coa_template;
DELETE FROM pm.code_prefix WHERE code IN ('coa_template', 'coa_template_account', 'legal_entity', 'tax_registration', 'dimension', 'dimension_value', 'account_determination');
