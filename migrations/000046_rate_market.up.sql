-- Kurs: a new type "market" (Kurs pasar), a market rate from an automatic source (e.g. ExchangeRate-API) that a
-- company chose (System Parameter EXCHANGE_RATE_SOURCE); kept apart from Bank Indonesia's middle rate.
ALTER TABLE pm.exchange_rate DROP CONSTRAINT exchange_rate_type_check;
ALTER TABLE pm.exchange_rate ADD CONSTRAINT exchange_rate_type_check CHECK (rate_type IN ('tax', 'bi_middle', 'bank_buy', 'bank_sell', 'internal', 'carrier', 'market'));
