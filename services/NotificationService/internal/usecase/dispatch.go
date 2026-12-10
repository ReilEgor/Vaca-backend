package usecase

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/ReilEgor/Vaca/services/NotificationService/internal/domain"
)

const (
	rateWindow = time.Hour
	maxBackoff = 6 * time.Hour
	// disabledRecheck is how soon a message of a disabled channel is looked at again.
	disabledRecheck = time.Minute
)

func (n *Notifier) limits(ctx context.Context) (perHour, attempts int) {
	if n.opts.Limits == nil {
		return n.opts.PerUserHourlyLimit, n.opts.MaxAttempts
	}
	return n.opts.Limits(ctx, n.opts.PerUserHourlyLimit, n.opts.MaxAttempts)
}

func (n *Notifier) maxAttempts(ctx context.Context) int {
	_, attempts := n.limits(ctx)
	return attempts
}

// Run delivers due notifications every interval until the context is canceled.
func (n *Notifier) Run(ctx context.Context, interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		if err := n.DispatchOnce(ctx); err != nil && ctx.Err() == nil {
			n.logger.Error("dispatch failed", slog.Any("error", err))
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// DispatchOnce claims the due notifications and sends one message per user and template.
// A crash between claim and mark leaves the items pending, so they are sent again after the lease.
func (n *Notifier) DispatchOnce(ctx context.Context) error {
	now := n.now()
	claimed, err := n.repo.Claim(ctx, now, n.opts.Lease, n.opts.BatchSize)
	if err != nil {
		return fmt.Errorf("claim: %w", err)
	}
	var errs []error
	for _, group := range groupByUser(claimed) {
		if err = n.deliver(ctx, group, now); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

type groupKey struct {
	userID   string
	template string
}

// groupByUser keeps the claim order and splits the items of one user by template.
func groupByUser(items []domain.Notification) [][]domain.Notification {
	index := map[groupKey]int{}
	var groups [][]domain.Notification
	for _, it := range items {
		k := groupKey{userID: it.UserID, template: templateFor(it.Type)}
		i, ok := index[k]
		if !ok {
			i = len(groups)
			index[k] = i
			groups = append(groups, nil)
		}
		groups[i] = append(groups[i], it)
	}
	return groups
}

func templateFor(t domain.Type) string {
	if t == domain.TypeNewVacancy {
		return TemplateVacancies
	}
	return TemplateMessage
}

func (n *Notifier) deliver(ctx context.Context, group []domain.Notification, now time.Time) error {
	userID := group[0].UserID
	name := templateFor(group[0].Type)

	// Vacancies are merged into a digest; other messages go one at a time.
	size := 1
	if name == TemplateVacancies {
		size = max(n.opts.DigestSize, 1)
	}
	if len(group) > size {
		if err := n.repo.Postpone(ctx, ids(group[size:]), now); err != nil {
			return fmt.Errorf("postpone rest: %w", err)
		}
		group = group[:size]
	}

	limited, err := n.overHourlyLimit(ctx, userID, now)
	if err != nil {
		return err
	}
	if limited {
		return n.postpone(ctx, group, now.Add(rateWindow))
	}

	tmpl, err := n.GetTemplate(ctx, name)
	if err != nil {
		return err
	}
	text, err := render(tmpl.Body, templateData{Name: group[0].RecipientName, Items: group})
	if err != nil {
		return n.fail(ctx, group, now, err)
	}
	if r := []rune(text); len(r) > maxTextRunes {
		text = string(r[:maxTextRunes])
	}

	err = n.sender.Send(ctx, group[0].ChatID, text)
	if errors.Is(err, domain.ErrChannelDisabled) {
		// Waiting for the channel is not a failed attempt.
		return n.postpone(ctx, group, now.Add(disabledRecheck))
	}
	if err != nil {
		return n.fail(ctx, group, now, err)
	}
	if err = n.repo.MarkSent(ctx, userID, ids(group), now); err != nil {
		return fmt.Errorf("mark sent: %w", err)
	}
	n.logger.Info("notification sent", slog.String("user_id", userID), slog.Int("items", len(group)))
	return nil
}

// overHourlyLimit reports whether the user already got as many messages as one hour allows.
func (n *Notifier) overHourlyLimit(ctx context.Context, userID string, now time.Time) (bool, error) {
	sent, err := n.repo.DeliveriesSince(ctx, userID, now.Add(-rateWindow))
	if err != nil {
		return false, fmt.Errorf("count deliveries: %w", err)
	}
	perHour, _ := n.limits(ctx)
	return sent >= perHour, nil
}

func (n *Notifier) postpone(ctx context.Context, group []domain.Notification, until time.Time) error {
	if err := n.repo.Postpone(ctx, ids(group), until); err != nil {
		return fmt.Errorf("postpone: %w", err)
	}
	return nil
}

// fail schedules a retry with exponential backoff, or gives up on a permanent error and after the last attempt.
func (n *Notifier) fail(ctx context.Context, group []domain.Notification, now time.Time, cause error) error {
	attempts := 0
	for _, it := range group {
		attempts = max(attempts, it.Attempts)
	}
	n.logger.Warn("delivery failed", slog.String("user_id", group[0].UserID),
		slog.Int("attempt", attempts), slog.Any("error", cause))

	if errors.Is(cause, domain.ErrPermanent) || attempts >= n.maxAttempts(ctx) {
		if err := n.repo.MarkFailed(ctx, ids(group), cause.Error()); err != nil {
			return fmt.Errorf("mark failed: %w", err)
		}
		return nil
	}
	if err := n.repo.Retry(ctx, ids(group), now.Add(backoff(n.opts.RetryBase, attempts)), cause.Error()); err != nil {
		return fmt.Errorf("schedule retry: %w", err)
	}
	return nil
}

// backoff doubles the base for every attempt already made, up to maxBackoff.
func backoff(base time.Duration, attempts int) time.Duration {
	d := base
	for i := 1; i < attempts && d < maxBackoff; i++ {
		d *= 2
	}
	return min(d, maxBackoff)
}

func ids(items []domain.Notification) []int64 {
	out := make([]int64, len(items))
	for i, it := range items {
		out[i] = it.ID
	}
	return out
}
