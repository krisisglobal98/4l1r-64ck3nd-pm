-- Nomor rekening as the invoice prints it (e.g. "244 3023 500"): the number kept in account_number has no spaces; the
-- printed form is the same digits and letters, grouped as the company writes them.
ALTER TABLE pm.company_bank_account ADD COLUMN print_number text;
