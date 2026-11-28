CREATE TABLE IF NOT EXISTS notifications (
    id             BIGSERIAL PRIMARY KEY,
    user_id        TEXT NOT NULL,
    chat_id        BIGINT NOT NULL,
    recipient_name TEXT NOT NULL DEFAULT '',
    type           TEXT NOT NULL CHECK (type IN ('new_vacancy', 'billing', 'system')),
    dedup_key      TEXT NOT NULL,
    title          TEXT NOT NULL,
    body           TEXT NOT NULL DEFAULT '',
    link           TEXT NOT NULL DEFAULT '',
    status         TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'sent', 'failed')),
    attempts       INT NOT NULL DEFAULT 0,
    last_error     TEXT NOT NULL DEFAULT '',
    not_before     TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    created_at     TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    sent_at        TIMESTAMPTZ,
    UNIQUE (user_id, dedup_key)
);

CREATE INDEX IF NOT EXISTS idx_notifications_due ON notifications (not_before) WHERE status = 'pending';
CREATE INDEX IF NOT EXISTS idx_notifications_user ON notifications (user_id, created_at DESC);

-- One row per message actually sent (a digest is one message); used for the per-user rate limit.
CREATE TABLE IF NOT EXISTS notification_deliveries (
    id      BIGSERIAL PRIMARY KEY,
    user_id TEXT NOT NULL,
    sent_at TIMESTAMPTZ NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_notification_deliveries_user ON notification_deliveries (user_id, sent_at);

CREATE TABLE IF NOT EXISTS notification_templates (
    name       TEXT PRIMARY KEY,
    body       TEXT NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
