-- The settings of the payment gateway (ТЗ 4.1.6.3); the table holds exactly one row.
CREATE TABLE IF NOT EXISTS billing_gateway_settings (
    id          BOOLEAN PRIMARY KEY DEFAULT TRUE CHECK (id),
    provider    TEXT NOT NULL DEFAULT 'sandbox',
    enabled     BOOLEAN NOT NULL DEFAULT TRUE,
    merchant_id TEXT NOT NULL DEFAULT '',
    secret      BYTEA
);

INSERT INTO billing_gateway_settings DEFAULT VALUES ON CONFLICT DO NOTHING;
