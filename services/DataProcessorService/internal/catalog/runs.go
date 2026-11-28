package catalog

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"

	outPkg "github.com/ReilEgor/Vaca/pkg"
	amqp "github.com/rabbitmq/amqp091-go"
)

const maxRuns = 500

// SaveRun appends a journal entry; a redelivered entry is ignored.
func (s *Store) SaveRun(ctx context.Context, r outPkg.ScrapeRun) error {
	keywords, errs := r.Keywords, r.Errors
	if keywords == nil {
		keywords = []string{}
	}
	if errs == nil {
		errs = []string{}
	}
	_, err := s.db.Exec(ctx, `
		INSERT INTO scrape_runs (id, task_id, source, keywords, status, requests, failed_requests,
			parse_errors, found, errors, started_at, finished_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)
		ON CONFLICT (id) DO NOTHING`,
		r.ID, r.TaskID, r.Source, keywords, r.Status, r.Requests, r.FailedRequests, r.ParseErrors, r.Found,
		errs, r.StartedAt, r.FinishedAt)
	if err != nil {
		return fmt.Errorf("save run: %w", err)
	}
	return nil
}

// Runs returns the journal of the period, newest first; an empty source means every source.
func (s *Store) Runs(ctx context.Context, source string, from, to time.Time) ([]outPkg.ScrapeRun, error) {
	rows, err := s.db.Query(ctx, `
		SELECT id, task_id, source, keywords, status, requests, failed_requests, parse_errors, found, errors,
			started_at, finished_at
		FROM scrape_runs
		WHERE ($1 = '' OR source = $1) AND started_at >= $2 AND started_at < $3
		ORDER BY started_at DESC LIMIT $4`, source, from, to, maxRuns)
	if err != nil {
		return nil, fmt.Errorf("runs: %w", err)
	}
	out, err := pgx.CollectRows(rows, pgx.RowToStructByPos[outPkg.ScrapeRun])
	if err != nil {
		return nil, fmt.Errorf("read runs: %w", err)
	}
	return out, nil
}

type runSaver interface {
	SaveRun(ctx context.Context, r outPkg.ScrapeRun) error
}

// ConsumeRuns stores the journal entries of the scrapers until the context is canceled.
func ConsumeRuns(ctx context.Context, ch *amqp.Channel, store runSaver) error {
	if _, err := ch.QueueDeclare(outPkg.RabbitMQRunQueue, true, false, false, false, nil); err != nil {
		return fmt.Errorf("declare run queue: %w", err)
	}
	msgs, err := ch.ConsumeWithContext(ctx, outPkg.RabbitMQRunQueue, "", false, false, false, false, nil)
	if err != nil {
		return fmt.Errorf("consume runs: %w", err)
	}
	for msg := range msgs {
		if err = handleRun(ctx, msg.Body, store); err != nil {
			requeue := !errors.Is(err, ErrInvalidInput)
			slog.Warn("run entry not stored", slog.Bool("requeue", requeue), slog.Any("error", err))
			if requeue {
				time.Sleep(time.Second)
			}
			if err = msg.Nack(false, requeue); err != nil {
				return fmt.Errorf("nack run: %w", err)
			}
			continue
		}
		if err = msg.Ack(false); err != nil {
			return fmt.Errorf("ack run: %w", err)
		}
	}
	if ctx.Err() != nil {
		return nil //nolint:nilerr // a canceled context is a normal shutdown.
	}
	return errors.New("the run channel was closed")
}

func handleRun(ctx context.Context, body []byte, store runSaver) error {
	var r outPkg.ScrapeRun
	if err := json.Unmarshal(body, &r); err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidInput, err)
	}
	if err := store.SaveRun(ctx, r); err != nil {
		return fmt.Errorf("store run: %w", err)
	}
	return nil
}
