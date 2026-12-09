-- Syarat Pembayaran in calendar months ("1 MONTH": 18 Aug -> 18 Sep, as LKT), before the days: due = basis date
-- + months + days. Terms named in months (LKT's "1 MONTH", "2 MONTH", "2 MONTH FROM ETD") get them; their days were
-- placeholders (0 or 1) from the migration.
ALTER TABLE pm.payment_term ADD COLUMN months integer NOT NULL DEFAULT 0;
ALTER TABLE pm.payment_term ADD CONSTRAINT payment_term_months_check CHECK (months BETWEEN 0 AND 24);
UPDATE pm.payment_term
SET months = substring(upper(name) FROM '^\s*(\d{1,2})\s*MONTHS?\M')::int, days = 0,
    basis = CASE WHEN upper(name) ~ '\mFROM ETD\M' THEN 'etd' ELSE basis END,
    updated_at = now(), version = version + 1
WHERE upper(name) ~ '^\s*\d{1,2}\s*MONTHS?\M' AND days IN (0, 1) AND basis <> 'cash' AND NOT is_deleted;
