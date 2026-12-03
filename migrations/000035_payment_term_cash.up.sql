-- Payment term basis "cash" (Tunai): paid on the spot, due on the invoice (or bill) date itself, days 0. Modules never
-- replace its 0 days with their default due days (that default is for other 0-day terms).
ALTER TABLE pm.payment_term DROP CONSTRAINT payment_term_basis_check,
    ADD CONSTRAINT payment_term_basis_check CHECK (basis IN ('cash', 'invoice_date', 'receipt_date', 'bl_date', 'etd', 'eta', 'end_of_month', 'delivery')),
    ADD CONSTRAINT payment_term_cash_days_check CHECK (basis <> 'cash' OR days = 0);
