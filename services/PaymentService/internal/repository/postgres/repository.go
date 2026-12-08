// Package postgres stores the billing data in PostgreSQL.
package postgres

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/ReilEgor/Vaca/dbkit"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ReilEgor/Vaca/services/PaymentService/internal/domain"
)

//go:embed migrations/*.up.sql
var migrationFiles embed.FS

var schema = dbkit.Schema{Files: migrationFiles, Table: "billing_schema_migrations", LockKey: 7_245_003}

// userLockNamespace separates the per-user advisory locks from other locks of the database.
const userLockNamespace = 7_245_100

// Repository implements domain.Repository.
type Repository struct {
	db *pgxpool.Pool
}

// Open connects, migrates and returns the repository with its cleanup function.
func Open(ctx context.Context, dsn string) (*Repository, func(), error) {
	pool, cleanup, err := dbkit.Open(ctx, dsn, schema)
	if err != nil {
		return nil, nil, fmt.Errorf("billing database: %w", err)
	}
	return &Repository{db: pool}, cleanup, nil
}

func affected(tag pgconn.CommandTag, err error) error {
	if err != nil {
		return fmt.Errorf("execute: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrNotFound
	}
	return nil
}

func wrap(op string, err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.ErrNotFound
	}
	return fmt.Errorf("%s: %w", op, err)
}

func collect[T any](rows pgx.Rows, scan func(pgx.Rows) (T, error)) ([]T, error) {
	defer rows.Close()
	out := []T{}
	for rows.Next() {
		item, err := scan(rows)
		if err != nil {
			return nil, fmt.Errorf("scan: %w", err)
		}
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read rows: %w", err)
	}
	return out, nil
}

const planColumns = `code, name, tier, price_cents, currency, period_days, trial_days, features, active`

func scanPlan(row pgx.Row) (domain.Plan, error) {
	var p domain.Plan
	err := row.Scan(&p.Code, &p.Name, &p.Tier, &p.PriceCents, &p.Currency, &p.PeriodDays, &p.TrialDays,
		&p.Features, &p.Active)
	return p, err //nolint:wrapcheck // callers add the context.
}

// ListPlans returns the plans, cheapest first.
func (r *Repository) ListPlans(ctx context.Context, includeInactive bool) ([]domain.Plan, error) {
	rows, err := r.db.Query(ctx,
		`SELECT `+planColumns+` FROM billing_plans WHERE active OR $1 ORDER BY price_cents, code`, includeInactive)
	if err != nil {
		return nil, fmt.Errorf("list plans: %w", err)
	}
	return collect(rows, func(rows pgx.Rows) (domain.Plan, error) { return scanPlan(rows) })
}

// GetPlan returns one plan.
func (r *Repository) GetPlan(ctx context.Context, code string) (*domain.Plan, error) {
	p, err := scanPlan(r.db.QueryRow(ctx, `SELECT `+planColumns+` FROM billing_plans WHERE code = $1`, code))
	if err != nil {
		return nil, wrap("get plan", err)
	}
	return &p, nil
}

// SavePlan inserts or replaces a plan.
func (r *Repository) SavePlan(ctx context.Context, p domain.Plan) error {
	_, err := r.db.Exec(ctx, `
		INSERT INTO billing_plans (`+planColumns+`) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
		ON CONFLICT (code) DO UPDATE SET name = EXCLUDED.name, tier = EXCLUDED.tier,
			price_cents = EXCLUDED.price_cents, currency = EXCLUDED.currency, period_days = EXCLUDED.period_days,
			trial_days = EXCLUDED.trial_days, features = EXCLUDED.features, active = EXCLUDED.active`,
		p.Code, p.Name, p.Tier, p.PriceCents, p.Currency, p.PeriodDays, p.TrialDays, p.Features, p.Active)
	if err != nil {
		return fmt.Errorf("save plan: %w", err)
	}
	return nil
}

// DeactivatePlan withdraws a plan.
func (r *Repository) DeactivatePlan(ctx context.Context, code string) error {
	return affected(r.db.Exec(ctx, `UPDATE billing_plans SET active = FALSE WHERE code = $1`, code))
}

const methodColumns = `id, user_id, token, brand, last4, exp_month, exp_year, is_default, label`

func scanMethod(row pgx.Row) (domain.PaymentMethod, error) {
	var m domain.PaymentMethod
	err := row.Scan(&m.ID, &m.UserID, &m.Token, &m.Brand, &m.Last4, &m.ExpMonth, &m.ExpYear, &m.IsDefault, &m.Label)
	m.Hosted = strings.HasPrefix(m.Token, domain.LiqPayTokenPrefix)
	return m, err //nolint:wrapcheck // callers add the context.
}

// ListMethods returns the cards of a user.
func (r *Repository) ListMethods(ctx context.Context, userID string) ([]domain.PaymentMethod, error) {
	rows, err := r.db.Query(ctx,
		`SELECT `+methodColumns+` FROM billing_payment_methods WHERE user_id = $1 ORDER BY id`, userID)
	if err != nil {
		return nil, fmt.Errorf("list methods: %w", err)
	}
	return collect(rows, func(rows pgx.Rows) (domain.PaymentMethod, error) { return scanMethod(rows) })
}

// AddMethod stores a card; the first card of a user becomes the default.
func (r *Repository) AddMethod(ctx context.Context, m domain.PaymentMethod) (*domain.PaymentMethod, error) {
	var out domain.PaymentMethod
	err := pgx.BeginFunc(ctx, r.db, func(tx pgx.Tx) error {
		if m.IsDefault {
			if _, err := tx.Exec(ctx,
				`UPDATE billing_payment_methods SET is_default = FALSE WHERE user_id = $1`, m.UserID); err != nil {
				return fmt.Errorf("clear default: %w", err)
			}
		}
		var err error
		out, err = scanMethod(tx.QueryRow(ctx, `
			INSERT INTO billing_payment_methods (user_id, token, brand, last4, exp_month, exp_year, is_default)
			VALUES ($1, $2, $3, $4, $5, $6,
				$7 OR NOT EXISTS (SELECT 1 FROM billing_payment_methods WHERE user_id = $1 AND is_default))
			RETURNING `+methodColumns,
			m.UserID, m.Token, m.Brand, m.Last4, m.ExpMonth, m.ExpYear, m.IsDefault))
		return err
	})
	if err != nil {
		return nil, fmt.Errorf("add method: %w", err)
	}
	return &out, nil
}

// SetDefaultMethod moves the default flag.
func (r *Repository) SetDefaultMethod(ctx context.Context, userID string, id int64) error {
	err := pgx.BeginFunc(ctx, r.db, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx,
			`UPDATE billing_payment_methods SET is_default = FALSE WHERE user_id = $1`, userID); err != nil {
			return fmt.Errorf("clear default: %w", err)
		}
		return affected(tx.Exec(ctx,
			`UPDATE billing_payment_methods SET is_default = TRUE WHERE user_id = $1 AND id = $2`, userID, id))
	})
	if err != nil {
		return fmt.Errorf("set default: %w", err)
	}
	return nil
}

// UpdateMethod stores the label and the expiry date of a card of the user.
func (r *Repository) UpdateMethod(ctx context.Context, m domain.PaymentMethod) (*domain.PaymentMethod, error) {
	out, err := scanMethod(r.db.QueryRow(ctx, `
		UPDATE billing_payment_methods SET label = $3, exp_month = $4, exp_year = $5
		WHERE user_id = $1 AND id = $2 RETURNING `+methodColumns,
		m.UserID, m.ID, m.Label, m.ExpMonth, m.ExpYear))
	if err != nil {
		return nil, wrap("update method", err)
	}
	return &out, nil
}

// DeleteMethod removes a card and promotes another one when the default was removed.
func (r *Repository) DeleteMethod(ctx context.Context, userID string, id int64) error {
	err := pgx.BeginFunc(ctx, r.db, func(tx pgx.Tx) error {
		if err := affected(tx.Exec(ctx,
			`DELETE FROM billing_payment_methods WHERE user_id = $1 AND id = $2`, userID, id)); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `
			UPDATE billing_payment_methods SET is_default = TRUE
			WHERE id = (SELECT MAX(id) FROM billing_payment_methods WHERE user_id = $1)
			  AND NOT EXISTS (SELECT 1 FROM billing_payment_methods WHERE user_id = $1 AND is_default)`, userID)
		if err != nil {
			return fmt.Errorf("promote default: %w", err)
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("delete method: %w", err)
	}
	return nil
}

// WithUserLock holds a session advisory lock of the user while fn runs.
func (r *Repository) WithUserLock(ctx context.Context, userID string, fn func(context.Context) error) error {
	conn, err := r.db.Acquire(ctx)
	if err != nil {
		return fmt.Errorf("acquire: %w", err)
	}
	defer conn.Release()
	if _, err = conn.Exec(ctx, `SELECT pg_advisory_lock($1, hashtext($2))`, userLockNamespace, userID); err != nil {
		return fmt.Errorf("lock user: %w", err)
	}
	defer func() {
		_, unlockErr := conn.Exec(context.WithoutCancel(ctx),
			`SELECT pg_advisory_unlock($1, hashtext($2))`, userLockNamespace, userID)
		if unlockErr != nil {
			slog.Warn("failed to unlock user", slog.Any("error", unlockErr))
		}
	}()
	return fn(ctx)
}

const subscriptionColumns = `user_id, plan_code, tier, status, period_end, auto_renew, trial_used,
	failed_attempts, next_attempt, reminded_for, synced`

func scanSubscription(row pgx.Row) (domain.Subscription, error) {
	var s domain.Subscription
	err := row.Scan(&s.UserID, &s.PlanCode, &s.Tier, &s.Status, &s.PeriodEnd, &s.AutoRenew, &s.TrialUsed,
		&s.FailedAttempts, &s.NextAttempt, &s.RemindedFor, &s.Synced)
	return s, err //nolint:wrapcheck // callers add the context.
}

// GetSubscription returns the subscription of a user.
func (r *Repository) GetSubscription(ctx context.Context, userID string) (*domain.Subscription, error) {
	s, err := scanSubscription(r.db.QueryRow(ctx,
		`SELECT `+subscriptionColumns+` FROM billing_subscriptions WHERE user_id = $1`, userID))
	if err != nil {
		return nil, wrap("get subscription", err)
	}
	return &s, nil
}

type execer interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}

func saveSubscription(ctx context.Context, db execer, s domain.Subscription) error {
	_, err := db.Exec(ctx, `
		INSERT INTO billing_subscriptions (`+subscriptionColumns+`)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
		ON CONFLICT (user_id) DO UPDATE SET plan_code = EXCLUDED.plan_code, tier = EXCLUDED.tier,
			status = EXCLUDED.status, period_end = EXCLUDED.period_end, auto_renew = EXCLUDED.auto_renew,
			trial_used = EXCLUDED.trial_used, failed_attempts = EXCLUDED.failed_attempts,
			next_attempt = EXCLUDED.next_attempt, reminded_for = EXCLUDED.reminded_for, synced = EXCLUDED.synced`,
		s.UserID, s.PlanCode, s.Tier, s.Status, s.PeriodEnd, s.AutoRenew, s.TrialUsed,
		s.FailedAttempts, s.NextAttempt, s.RemindedFor, s.Synced)
	if err != nil {
		return fmt.Errorf("save subscription: %w", err)
	}
	return nil
}

// SaveSubscription inserts or replaces the subscription.
func (r *Repository) SaveSubscription(ctx context.Context, s domain.Subscription) error {
	return saveSubscription(ctx, r.db, s)
}

func (r *Repository) subscriptions(ctx context.Context, where string, args ...any) ([]domain.Subscription, error) {
	rows, err := r.db.Query(ctx, `SELECT `+subscriptionColumns+` FROM billing_subscriptions WHERE `+where, args...)
	if err != nil {
		return nil, fmt.Errorf("query subscriptions: %w", err)
	}
	return collect(rows, func(rows pgx.Rows) (domain.Subscription, error) { return scanSubscription(rows) })
}

// Due lists ended live subscriptions that may be attempted now.
func (r *Repository) Due(ctx context.Context, now time.Time, limit int) ([]domain.Subscription, error) {
	return r.subscriptions(ctx,
		`status <> 'expired' AND period_end <= $1 AND next_attempt <= $1 ORDER BY period_end LIMIT $2`, now, limit)
}

// Renewing lists subscriptions that need the upcoming charge reminder.
func (r *Repository) Renewing(ctx context.Context, before time.Time, limit int) ([]domain.Subscription, error) {
	return r.subscriptions(ctx, `status IN ('active', 'trialing') AND auto_renew AND period_end <= $1
		AND reminded_for IS DISTINCT FROM period_end ORDER BY period_end LIMIT $2`, before, limit)
}

// Unsynced lists subscriptions the UserService does not know about yet.
func (r *Repository) Unsynced(ctx context.Context, limit int) ([]domain.Subscription, error) {
	return r.subscriptions(ctx, `NOT synced ORDER BY period_end LIMIT $1`, limit)
}

const txColumns = `id, user_id, plan_code, amount_cents, currency, kind, status, gateway_ref, idempotency_key,
	refund_of, error, created_at`

func scanTx(row pgx.Row, extra ...any) (domain.Transaction, error) {
	var t domain.Transaction
	dest := []any{
		&t.ID, &t.UserID, &t.PlanCode, &t.AmountCents, &t.Currency, &t.Kind, &t.Status, &t.GatewayRef,
		&t.IdempotencyKey, &t.RefundOf, &t.Error, &t.CreatedAt,
	}
	err := row.Scan(append(dest, extra...)...)
	return t, err //nolint:wrapcheck // callers add the context.
}

// BeginTransaction inserts a pending transaction or returns the one with the same key.
func (r *Repository) BeginTransaction(
	ctx context.Context, t domain.Transaction,
) (*domain.Transaction, bool, error) {
	stored, err := scanTx(r.db.QueryRow(ctx, `
		INSERT INTO billing_transactions
			(user_id, plan_code, amount_cents, currency, kind, status, idempotency_key, refund_of)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		ON CONFLICT (idempotency_key) DO NOTHING
		RETURNING `+txColumns,
		t.UserID, t.PlanCode, t.AmountCents, t.Currency, t.Kind, t.Status, t.IdempotencyKey, t.RefundOf))
	if err == nil {
		return &stored, true, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return nil, false, fmt.Errorf("insert transaction: %w", err)
	}
	stored, err = scanTx(r.db.QueryRow(ctx,
		`SELECT `+txColumns+` FROM billing_transactions WHERE idempotency_key = $1`, t.IdempotencyKey))
	if err != nil {
		return nil, false, wrap("read transaction", err)
	}
	return &stored, false, nil
}

// FinishTransaction stores the outcome and the subscription atomically.
func (r *Repository) FinishTransaction(
	ctx context.Context, t domain.Transaction, s *domain.Subscription,
) error {
	err := pgx.BeginFunc(ctx, r.db, func(tx pgx.Tx) error {
		if err := affected(tx.Exec(ctx,
			`UPDATE billing_transactions SET status = $2, gateway_ref = $3, error = $4, amount_cents = $5
				WHERE id = $1`,
			t.ID, t.Status, t.GatewayRef, t.Error, t.AmountCents)); err != nil {
			return err
		}
		if s == nil {
			return nil
		}
		return saveSubscription(ctx, tx, *s)
	})
	if err != nil {
		return fmt.Errorf("finish transaction: %w", err)
	}
	return nil
}

// Refunds lists the refunds of a charge.
func (r *Repository) Refunds(ctx context.Context, chargeID int64) ([]domain.Transaction, error) {
	rows, err := r.db.Query(ctx,
		`SELECT `+txColumns+` FROM billing_transactions WHERE refund_of = $1 ORDER BY id`, chargeID)
	if err != nil {
		return nil, fmt.Errorf("list refunds: %w", err)
	}
	return collect(rows, func(rows pgx.Rows) (domain.Transaction, error) { return scanTx(rows) })
}

// GetTransaction returns one transaction.
func (r *Repository) GetTransaction(ctx context.Context, id int64) (*domain.Transaction, error) {
	t, err := scanTx(r.db.QueryRow(ctx, `SELECT `+txColumns+` FROM billing_transactions WHERE id = $1`, id))
	if err != nil {
		return nil, wrap("get transaction", err)
	}
	return &t, nil
}

// ListTransactions returns a page of the history of a user and its size.
func (r *Repository) ListTransactions(
	ctx context.Context, userID string, limit, offset int,
) ([]domain.Transaction, int64, error) {
	rows, err := r.db.Query(ctx, `SELECT `+txColumns+`,
		(SELECT COALESCE(SUM(back.amount_cents), 0)::BIGINT FROM billing_transactions back
			WHERE back.refund_of = billing_transactions.id AND back.status = 'succeeded'),
		COUNT(*) OVER () FROM billing_transactions
		WHERE user_id = $1 ORDER BY created_at DESC, id DESC LIMIT $2 OFFSET $3`, userID, limit, offset)
	if err != nil {
		return nil, 0, fmt.Errorf("list transactions: %w", err)
	}
	var total int64
	out, err := collect(rows, func(rows pgx.Rows) (domain.Transaction, error) {
		var refunded int64
		t, scanErr := scanTx(rows, &refunded, &total)
		t.RefundedCents = refunded
		return t, scanErr
	})
	if err != nil {
		return nil, 0, err
	}
	return out, total, nil
}

// Stats sums the money and counts the live subscriptions per plan.
func (r *Repository) Stats(ctx context.Context) (domain.Stats, error) {
	s := domain.Stats{ByPlan: map[string]int64{}}
	err := r.db.QueryRow(ctx, `
		SELECT COALESCE(SUM(amount_cents) FILTER (WHERE kind = 'charge' AND status = 'succeeded'), 0),
		       COALESCE(SUM(amount_cents) FILTER (WHERE kind = 'refund' AND status = 'succeeded'), 0),
		       COUNT(*) FILTER (WHERE kind = 'charge' AND status = 'failed')
		FROM billing_transactions`).Scan(&s.ChargedCents, &s.RefundedCents, &s.FailedCharges)
	if err != nil {
		return s, fmt.Errorf("money stats: %w", err)
	}
	rows, err := r.db.Query(ctx,
		`SELECT plan_code, COUNT(*) FROM billing_subscriptions WHERE status <> 'expired' GROUP BY plan_code`)
	if err != nil {
		return s, fmt.Errorf("plan stats: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var code string
		var n int64
		if err = rows.Scan(&code, &n); err != nil {
			return s, fmt.Errorf("scan plan stats: %w", err)
		}
		s.ByPlan[code] = n
	}
	if err = rows.Err(); err != nil {
		return s, fmt.Errorf("read plan stats: %w", err)
	}
	return s, nil
}
