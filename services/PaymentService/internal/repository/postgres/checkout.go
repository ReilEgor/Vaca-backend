package postgres

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ReilEgor/Vaca/services/PaymentService/internal/domain"
)

const checkoutColumns = `order_id, user_id, plan_code, trial, amount_cents, currency, status, created_at`

func scanCheckout(row pgx.Row) (domain.Checkout, error) {
	var c domain.Checkout
	err := row.Scan(&c.OrderID, &c.UserID, &c.PlanCode, &c.Trial, &c.AmountCents, &c.Currency, &c.Status,
		&c.CreatedAt)
	return c, err //nolint:wrapcheck // callers add the context.
}

// SaveCheckout inserts an order or updates its status.
func (r *Repository) SaveCheckout(ctx context.Context, c domain.Checkout) error {
	_, err := r.db.Exec(ctx, `
		INSERT INTO billing_checkouts (`+checkoutColumns+`) VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		ON CONFLICT (order_id) DO UPDATE SET status = EXCLUDED.status`,
		c.OrderID, c.UserID, c.PlanCode, c.Trial, c.AmountCents, c.Currency, c.Status, c.CreatedAt)
	if err != nil {
		return fmt.Errorf("save checkout: %w", err)
	}
	return nil
}

// GetCheckout returns one order.
func (r *Repository) GetCheckout(ctx context.Context, orderID string) (*domain.Checkout, error) {
	c, err := scanCheckout(r.db.QueryRow(ctx,
		`SELECT `+checkoutColumns+` FROM billing_checkouts WHERE order_id = $1`, orderID))
	if err != nil {
		return nil, wrap("get checkout", err)
	}
	return &c, nil
}

// PendingCheckouts lists the unpaid orders created after the moment, oldest first.
func (r *Repository) PendingCheckouts(ctx context.Context, since time.Time, limit int) ([]domain.Checkout, error) {
	rows, err := r.db.Query(ctx, `SELECT `+checkoutColumns+` FROM billing_checkouts
		WHERE status = 'pending' AND created_at > $1 ORDER BY created_at LIMIT $2`, since, limit)
	if err != nil {
		return nil, fmt.Errorf("list checkouts: %w", err)
	}
	return collect(rows, func(rows pgx.Rows) (domain.Checkout, error) { return scanCheckout(rows) })
}
