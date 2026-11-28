-- The settings of the delivery channels (ТЗ 4.1.5.3); the table holds exactly one row.
CREATE TABLE IF NOT EXISTS notification_channel_settings (
    id                    BOOLEAN PRIMARY KEY DEFAULT TRUE CHECK (id),
    telegram_enabled      BOOLEAN NOT NULL DEFAULT TRUE,
    per_user_hourly_limit INT NOT NULL DEFAULT 0,
    max_attempts          INT NOT NULL DEFAULT 0,
    telegram_token        BYTEA
);

INSERT INTO notification_channel_settings DEFAULT VALUES ON CONFLICT DO NOTHING;
