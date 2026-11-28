CREATE TABLE IF NOT EXISTS billing_plans (
    code        TEXT PRIMARY KEY,
    name        TEXT NOT NULL,
    tier        TEXT NOT NULL CHECK (tier IN ('default', 'pro')),
    price_cents BIGINT NOT NULL CHECK (price_cents >= 0),
    currency    TEXT NOT NULL,
    period_days INT NOT NULL DEFAULT 0,
    trial_days  INT NOT NULL DEFAULT 0,
    features    TEXT[] NOT NULL DEFAULT '{}',
    active      BOOLEAN NOT NULL DEFAULT TRUE
);

INSERT INTO billing_plans (code, name, tier, price_cents, currency, period_days, trial_days, features) VALUES
    ('default', 'Default', 'default', 0, 'USD', 0, 0,
     '{"Vacancy search and filters","Up to 3 active subscriptions","Telegram notifications"}'),
    ('pro', 'Pro', 'pro', 999, 'USD', 30, 7,
     '{"Everything in Default","Up to 20 active subscriptions","7-day free trial"}')
ON CONFLICT (code) DO NOTHING;

CREATE TABLE IF NOT EXISTS billing_payment_methods (
    id         BIGSERIAL PRIMARY KEY,
    user_id    TEXT NOT NULL,
    token      TEXT NOT NULL,
    brand      TEXT NOT NULL,
    last4      CHAR(4) NOT NULL,
    exp_month  INT NOT NULL,
    exp_year   INT NOT NULL,
    is_default BOOLEAN NOT NULL DEFAULT FALSE
);

CREATE INDEX IF NOT EXISTS idx_billing_methods_user ON billing_payment_methods (user_id);
CREATE UNIQUE INDEX IF NOT EXISTS idx_billing_methods_default
    ON billing_payment_methods (user_id) WHERE is_default;

CREATE TABLE IF NOT EXISTS billing_subscriptions (
    user_id         TEXT PRIMARY KEY,
    plan_code       TEXT NOT NULL,
    tier            TEXT NOT NULL,
    status          TEXT NOT NULL CHECK (status IN ('trialing', 'active', 'past_due', 'expired')),
    period_end      TIMESTAMPTZ NOT NULL,
    auto_renew      BOOLEAN NOT NULL,
    trial_used      BOOLEAN NOT NULL,
    failed_attempts INT NOT NULL DEFAULT 0,
    next_attempt    TIMESTAMPTZ NOT NULL,
    reminded_for    TIMESTAMPTZ,
    synced          BOOLEAN NOT NULL DEFAULT FALSE
);

CREATE INDEX IF NOT EXISTS idx_billing_subscriptions_end ON billing_subscriptions (period_end)
    WHERE status <> 'expired';

CREATE TABLE IF NOT EXISTS billing_transactions (
    id              BIGSERIAL PRIMARY KEY,
    user_id         TEXT NOT NULL,
    plan_code       TEXT NOT NULL,
    amount_cents    BIGINT NOT NULL,
    currency        TEXT NOT NULL,
    kind            TEXT NOT NULL CHECK (kind IN ('charge', 'refund')),
    status          TEXT NOT NULL CHECK (status IN ('pending', 'succeeded', 'failed')),
    gateway_ref     TEXT NOT NULL DEFAULT '',
    idempotency_key TEXT NOT NULL UNIQUE,
    refund_of       BIGINT UNIQUE REFERENCES billing_transactions (id),
    error           TEXT NOT NULL DEFAULT '',
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_billing_transactions_user ON billing_transactions (user_id, created_at DESC);
