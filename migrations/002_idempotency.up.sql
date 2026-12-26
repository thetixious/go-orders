ALTER TABLE orders ADD COLUMN idempotency_key text UNIQUE;
