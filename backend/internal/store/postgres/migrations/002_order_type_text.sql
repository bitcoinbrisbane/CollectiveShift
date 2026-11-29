-- Swyftx order types are sent by name (MARKET_BUY, LIMIT_SELL, ...), see #3.
ALTER TABLE trades ALTER COLUMN order_type TYPE TEXT USING (
    CASE order_type::text
        WHEN '1' THEN 'MARKET_BUY'  WHEN '2' THEN 'MARKET_SELL'
        WHEN '3' THEN 'LIMIT_BUY'   WHEN '4' THEN 'LIMIT_SELL'
        WHEN '5' THEN 'STOP_LIMIT_BUY' WHEN '6' THEN 'STOP_LIMIT_SELL'
        ELSE order_type::text
    END);
