-- Potongan / voucher: a charge a vendor gives back (e.g. a shipping line's VOUCHER), bought at a negative price. Only a
-- charge paid to a vendor may be one; modules allow a negative price only on such a charge.
ALTER TABLE pm.charge_code ADD COLUMN is_discount boolean NOT NULL DEFAULT false;
ALTER TABLE pm.charge_code ADD CONSTRAINT charge_code_discount_check CHECK (NOT is_discount OR is_payable);
