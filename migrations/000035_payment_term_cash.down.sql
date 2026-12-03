UPDATE pm.payment_term SET basis = 'invoice_date' WHERE basis = 'cash';
ALTER TABLE pm.payment_term DROP CONSTRAINT payment_term_cash_days_check, DROP CONSTRAINT payment_term_basis_check,
    ADD CONSTRAINT payment_term_basis_check CHECK (basis IN ('invoice_date', 'receipt_date', 'bl_date', 'etd', 'eta', 'end_of_month', 'delivery'));
