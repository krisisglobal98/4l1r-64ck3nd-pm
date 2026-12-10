DELETE FROM pm.exchange_rate WHERE rate_type = 'market';
ALTER TABLE pm.exchange_rate DROP CONSTRAINT exchange_rate_type_check;
ALTER TABLE pm.exchange_rate ADD CONSTRAINT exchange_rate_type_check CHECK (rate_type IN ('tax', 'bi_middle', 'bank_buy', 'bank_sell', 'internal', 'carrier'));
