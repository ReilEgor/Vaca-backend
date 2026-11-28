package postgres

import (
	"context"
	"fmt"

	"github.com/ReilEgor/Vaca/services/PaymentService/internal/gateway"
)

// GatewaySettings implements gateway.Repository.
func (r *Repository) GatewaySettings(ctx context.Context) (gateway.Stored, error) {
	var s gateway.Stored
	err := r.db.QueryRow(ctx, `SELECT provider, enabled, merchant_id, secret FROM billing_gateway_settings`).
		Scan(&s.Provider, &s.Enabled, &s.MerchantID, &s.Secret)
	if err != nil {
		return s, fmt.Errorf("select gateway settings: %w", err)
	}
	return s, nil
}

// SaveGatewaySettings implements gateway.Repository.
func (r *Repository) SaveGatewaySettings(ctx context.Context, s gateway.Stored) error {
	return affected(r.db.Exec(ctx,
		`UPDATE billing_gateway_settings SET provider = $1, enabled = $2, merchant_id = $3, secret = $4`,
		s.Provider, s.Enabled, s.MerchantID, s.Secret))
}
