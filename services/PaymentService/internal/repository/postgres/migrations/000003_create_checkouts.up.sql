-- Orders paid on the page of the payment provider; an empty plan only adds a card.
CREATE TABLE IF NOT EXISTS billing_checkouts (
    order_id     TEXT PRIMARY KEY,
    user_id      TEXT NOT NULL,
    plan_code    TEXT NOT NULL,
    trial        BOOLEAN NOT NULL,
    amount_cents BIGINT NOT NULL,
    currency     TEXT NOT NULL,
    status       TEXT NOT NULL CHECK (status IN ('pending', 'paid', 'failed')),
    created_at   TIMESTAMPTZ NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_billing_checkouts_pending ON billing_checkouts (created_at)
    WHERE status = 'pending';
