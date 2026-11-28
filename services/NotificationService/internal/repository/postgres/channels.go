package postgres

import (
	"context"
	"fmt"

	"github.com/ReilEgor/Vaca/services/NotificationService/internal/channels"
)

// ChannelSettings implements channels.Repository.
func (r *Repository) ChannelSettings(ctx context.Context) (channels.Stored, error) {
	var s channels.Stored
	err := r.db.QueryRow(ctx, `
		SELECT telegram_enabled, per_user_hourly_limit, max_attempts, telegram_token
		FROM notification_channel_settings`).
		Scan(&s.TelegramEnabled, &s.PerUserHourlyLimit, &s.MaxAttempts, &s.Token)
	if err != nil {
		return s, fmt.Errorf("select channel settings: %w", err)
	}
	return s, nil
}

// SaveChannelSettings implements channels.Repository.
func (r *Repository) SaveChannelSettings(ctx context.Context, s channels.Stored) error {
	_, err := r.db.Exec(ctx, `
		UPDATE notification_channel_settings
		SET telegram_enabled = $1, per_user_hourly_limit = $2, max_attempts = $3, telegram_token = $4`,
		s.TelegramEnabled, s.PerUserHourlyLimit, s.MaxAttempts, s.Token)
	if err != nil {
		return fmt.Errorf("update channel settings: %w", err)
	}
	return nil
}
