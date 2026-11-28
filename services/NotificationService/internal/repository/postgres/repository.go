// Package postgres implements the outbox of the NotificationService on PostgreSQL.
package postgres

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/ReilEgor/Vaca/dbkit"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ReilEgor/Vaca/services/NotificationService/internal/domain"
)

//go:embed migrations/*.up.sql
var migrationFiles embed.FS

var schema = dbkit.Schema{Files: migrationFiles, Table: "notification_schema_migrations", LockKey: 7_245_002}

// Repository implements domain.Repository.
type Repository struct {
	db *pgxpool.Pool
}

// Open connects, migrates and returns the repository with its cleanup function.
func Open(ctx context.Context, dsn string) (*Repository, func(), error) {
	pool, cleanup, err := dbkit.Open(ctx, dsn, schema)
	if err != nil {
		return nil, nil, fmt.Errorf("notification database: %w", err)
	}
	return &Repository{db: pool}, cleanup, nil
}

const insertQuery = `
INSERT INTO notifications (user_id, chat_id, recipient_name, type, dedup_key, title, body, link, not_before)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
ON CONFLICT (user_id, dedup_key) DO NOTHING`

// Enqueue inserts the items in one transaction and skips the duplicates.
func (r *Repository) Enqueue(ctx context.Context, items []domain.Notification) (int, error) {
	tx, err := r.db.Begin(ctx)
	if err != nil {
		return 0, fmt.Errorf("begin: %w", err)
	}
	defer dbkit.Rollback(ctx, tx)

	added := 0
	for _, n := range items {
		tag, execErr := tx.Exec(ctx, insertQuery,
			n.UserID, n.ChatID, n.RecipientName, n.Type, n.DedupKey, n.Title, n.Body, n.Link, n.NotBefore)
		if execErr != nil {
			return 0, fmt.Errorf("insert notification: %w", execErr)
		}
		added += int(tag.RowsAffected())
	}
	if err = tx.Commit(ctx); err != nil {
		return 0, fmt.Errorf("commit: %w", err)
	}
	return added, nil
}

const columns = `id, user_id, chat_id, recipient_name, type, title, body, link, status, attempts, last_error,
	not_before, created_at, sent_at`

func scan(row pgx.Row, extra ...any) (domain.Notification, error) {
	var n domain.Notification
	dest := []any{
		&n.ID, &n.UserID, &n.ChatID, &n.RecipientName, &n.Type, &n.Title, &n.Body, &n.Link, &n.Status,
		&n.Attempts, &n.LastError, &n.NotBefore, &n.CreatedAt, &n.SentAt,
	}
	if err := row.Scan(append(dest, extra...)...); err != nil {
		return n, fmt.Errorf("scan notification: %w", err)
	}
	return n, nil
}

// SKIP LOCKED lets several replicas dispatch without taking the same rows.
const claimQuery = `
UPDATE notifications SET not_before = $2, attempts = attempts + 1
WHERE id IN (
    SELECT id FROM notifications
    WHERE status = 'pending' AND not_before <= $1
    ORDER BY not_before, id
    LIMIT $3
    FOR UPDATE SKIP LOCKED
)
RETURNING ` + columns

// Claim leases due notifications, oldest first.
func (r *Repository) Claim(
	ctx context.Context, now time.Time, lease time.Duration, limit int,
) ([]domain.Notification, error) {
	rows, err := r.db.Query(ctx, claimQuery, now, now.Add(lease), limit)
	if err != nil {
		return nil, fmt.Errorf("claim: %w", err)
	}
	defer rows.Close()

	var out []domain.Notification
	for rows.Next() {
		n, scanErr := scan(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		out = append(out, n)
	}
	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("read claimed: %w", err)
	}
	// RETURNING has no defined order.
	slices.SortFunc(out, func(a, b domain.Notification) int { return int(a.ID - b.ID) })
	return out, nil
}

// MarkSent closes the items and records one delivery for the rate limit.
func (r *Repository) MarkSent(ctx context.Context, userID string, ids []int64, now time.Time) error {
	tx, err := r.db.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin: %w", err)
	}
	defer dbkit.Rollback(ctx, tx)

	if _, err = tx.Exec(ctx,
		`UPDATE notifications SET status = 'sent', sent_at = $2, last_error = '' WHERE id = ANY($1)`,
		ids, now); err != nil {
		return fmt.Errorf("mark sent: %w", err)
	}
	if _, err = tx.Exec(ctx,
		`INSERT INTO notification_deliveries (user_id, sent_at) VALUES ($1, $2)`, userID, now); err != nil {
		return fmt.Errorf("record delivery: %w", err)
	}
	if err = tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit: %w", err)
	}
	return nil
}

// Postpone reschedules the items and gives back the attempt taken by the claim.
func (r *Repository) Postpone(ctx context.Context, ids []int64, until time.Time) error {
	_, err := r.db.Exec(ctx,
		`UPDATE notifications SET not_before = $2, attempts = GREATEST(attempts - 1, 0) WHERE id = ANY($1)`,
		ids, until)
	if err != nil {
		return fmt.Errorf("postpone: %w", err)
	}
	return nil
}

// Retry records the failure and schedules the next attempt.
func (r *Repository) Retry(ctx context.Context, ids []int64, until time.Time, reason string) error {
	_, err := r.db.Exec(ctx,
		`UPDATE notifications SET not_before = $2, last_error = $3 WHERE id = ANY($1)`, ids, until, reason)
	if err != nil {
		return fmt.Errorf("retry: %w", err)
	}
	return nil
}

// MarkFailed gives up on the items.
func (r *Repository) MarkFailed(ctx context.Context, ids []int64, reason string) error {
	_, err := r.db.Exec(ctx,
		`UPDATE notifications SET status = 'failed', last_error = $2 WHERE id = ANY($1)`, ids, reason)
	if err != nil {
		return fmt.Errorf("mark failed: %w", err)
	}
	return nil
}

// DeliveriesSince counts the messages sent to the user after since.
func (r *Repository) DeliveriesSince(ctx context.Context, userID string, since time.Time) (int, error) {
	var n int
	err := r.db.QueryRow(ctx,
		`SELECT COUNT(*) FROM notification_deliveries WHERE user_id = $1 AND sent_at > $2`, userID, since).Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("count deliveries: %w", err)
	}
	return n, nil
}

const listQuery = `
SELECT ` + columns + `, COUNT(*) OVER () FROM notifications
WHERE ($1 = '' OR user_id = $1) AND ($2 = '' OR status = $2)
ORDER BY created_at DESC, id DESC
LIMIT $3 OFFSET $4`

// List returns a page of the journal and the total number of matches.
func (r *Repository) List(ctx context.Context, f domain.LogFilter) ([]domain.Notification, int64, error) {
	rows, err := r.db.Query(ctx, listQuery, f.UserID, string(f.Status), f.Limit, f.Offset)
	if err != nil {
		return nil, 0, fmt.Errorf("list: %w", err)
	}
	defer rows.Close()

	out := []domain.Notification{}
	var total int64
	for rows.Next() {
		n, scanErr := scan(rows, &total)
		if scanErr != nil {
			return nil, 0, scanErr
		}
		out = append(out, n)
	}
	if err = rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("read list: %w", err)
	}
	return out, total, nil
}

// Stats counts the outbox by status.
func (r *Repository) Stats(ctx context.Context) (domain.Stats, error) {
	var s domain.Stats
	err := r.db.QueryRow(ctx, `
		SELECT COUNT(*) FILTER (WHERE status = 'pending'),
		       COUNT(*) FILTER (WHERE status = 'sent'),
		       COUNT(*) FILTER (WHERE status = 'failed')
		FROM notifications`).Scan(&s.Pending, &s.Sent, &s.Failed)
	if err != nil {
		return domain.Stats{}, fmt.Errorf("stats: %w", err)
	}
	return s, nil
}

// Requeue resets a failed notification; other states are reported as not found.
func (r *Repository) Requeue(ctx context.Context, id int64, now time.Time) error {
	tag, err := r.db.Exec(ctx, `
		UPDATE notifications SET status = 'pending', attempts = 0, not_before = $2
		WHERE id = $1 AND status = 'failed'`, id, now)
	if err != nil {
		return fmt.Errorf("requeue: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrNotFound
	}
	return nil
}

// GetTemplate returns a saved template.
func (r *Repository) GetTemplate(ctx context.Context, name string) (*domain.Template, error) {
	var t domain.Template
	err := r.db.QueryRow(ctx,
		`SELECT name, body, updated_at FROM notification_templates WHERE name = $1`, name,
	).Scan(&t.Name, &t.Body, &t.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, domain.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get template: %w", err)
	}
	return &t, nil
}

// SaveTemplate inserts or replaces a template.
func (r *Repository) SaveTemplate(ctx context.Context, name, body string) (*domain.Template, error) {
	var t domain.Template
	err := r.db.QueryRow(ctx, `
		INSERT INTO notification_templates (name, body) VALUES ($1, $2)
		ON CONFLICT (name) DO UPDATE SET body = EXCLUDED.body, updated_at = NOW()
		RETURNING name, body, updated_at`, name, body).Scan(&t.Name, &t.Body, &t.UpdatedAt)
	if err != nil {
		return nil, fmt.Errorf("save template: %w", err)
	}
	return &t, nil
}
