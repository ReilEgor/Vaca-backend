package usecase

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"time"

	"github.com/ReilEgor/Vaca/services/PaymentService/internal/domain"
)

const jobBatch = 100

// Run executes the billing jobs every interval until the context is canceled.
func (b *Billing) Run(ctx context.Context, interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		if err := b.Tick(ctx); err != nil && ctx.Err() == nil {
			b.logger.Error("billing jobs failed", slog.Any("error", err))
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// Tick sends the reminders, renews or expires the ended subscriptions and retries plan syncs.
// A failure of one user does not stop the others.
func (b *Billing) Tick(ctx context.Context) error {
	return errors.Join(b.checkPending(ctx), b.remind(ctx), b.renewDue(ctx), b.syncPending(ctx))
}

// remind warns about the next charge three days ahead (ТЗ 4.1.6.4).
func (b *Billing) remind(ctx context.Context) error {
	subs, err := b.repo.Renewing(ctx, b.now().Add(reminderBefore), jobBatch)
	if err != nil {
		return fmt.Errorf("list renewing: %w", err)
	}
	var errs []error
	for _, s := range subs {
		end := s.PeriodEnd
		key := "renewal:" + strconv.FormatInt(end.Unix(), 10)
		body := "Your " + s.PlanCode + " subscription will be charged on " + end.UTC().Format(time.DateOnly) +
			". You can cancel auto-renewal in your profile."
		if err = b.reminders.Notify(ctx, s.UserID, key, "Upcoming payment", body); err != nil {
			errs = append(errs, fmt.Errorf("remind %s: %w", s.UserID, err))
			continue
		}
		s.RemindedFor = &end
		if err = b.save(ctx, s); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func (b *Billing) renewDue(ctx context.Context) error {
	subs, err := b.repo.Due(ctx, b.now(), jobBatch)
	if err != nil {
		return fmt.Errorf("list due: %w", err)
	}
	var errs []error
	for _, s := range subs {
		if err = b.renew(ctx, s.UserID); err != nil {
			errs = append(errs, fmt.Errorf("renew %s: %w", s.UserID, err))
		}
	}
	return errors.Join(errs...)
}

// renew charges one ended subscription, or expires it. The row is read again under the lock,
// so a concurrent change made by the user wins.
func (b *Billing) renew(ctx context.Context, userID string) error {
	var result *domain.Subscription
	err := b.repo.WithUserLock(ctx, userID, func(ctx context.Context) error {
		s, err := b.Subscription(ctx, userID)
		if err != nil {
			return err
		}
		now := b.now()
		if !s.Live() || s.PeriodEnd.After(now) || s.NextAttempt.After(now) {
			return nil
		}
		result = s
		if !s.AutoRenew {
			expire(s, now)
			return b.save(ctx, *s)
		}
		return b.chargeRenewal(ctx, s)
	})
	if err != nil {
		return fmt.Errorf("locked renewal: %w", err)
	}
	if result != nil {
		b.sync(ctx, *result)
	}
	return nil
}

func (b *Billing) chargeRenewal(ctx context.Context, s *domain.Subscription) error {
	plan, err := b.repo.GetPlan(ctx, s.PlanCode)
	if err != nil {
		return fmt.Errorf("get plan: %w", err)
	}
	next := *s
	next.Status, next.Synced, next.FailedAttempts, next.NextAttempt = domain.StatusActive, false, 0, time.Time{}
	next.PeriodEnd = b.now().Add(time.Duration(plan.PeriodDays) * day)

	method, err := b.defaultMethod(ctx, s.UserID)
	if err == nil {
		// One key per period and attempt: a crash repeats the same key, a decline moves to the next one.
		key := "renew:" + s.UserID + ":" + strconv.FormatInt(s.PeriodEnd.Unix(), 10) +
			":" + strconv.Itoa(s.FailedAttempts)
		err = b.charge(ctx, s.UserID, *plan, method.Token, key, next)
	}
	switch {
	case err == nil:
		*s = next
		return nil
	case !errors.Is(err, domain.ErrPaymentDeclined) && !errors.Is(err, domain.ErrNoPaymentMethod):
		return err // the gateway is down: try again on the next tick
	}

	s.FailedAttempts++
	s.Status, s.Synced = domain.StatusPastDue, false
	s.NextAttempt = b.now().Add(day)
	if s.FailedAttempts >= maxFailedTries {
		expire(s, b.now())
	}
	if err = b.save(ctx, *s); err != nil {
		return err
	}
	key := "declined:" + strconv.FormatInt(b.now().Unix()/int64(day.Seconds()), 10)
	if err = b.reminders.Notify(ctx, s.UserID, key, "Payment failed",
		"We could not charge your card. Please check your payment method."); err != nil {
		b.logger.Warn("cannot notify about the decline", slog.Any("error", err))
	}
	return nil
}

func (b *Billing) syncPending(ctx context.Context) error {
	subs, err := b.repo.Unsynced(ctx, jobBatch)
	if err != nil {
		return fmt.Errorf("list unsynced: %w", err)
	}
	for _, s := range subs {
		b.sync(ctx, s)
	}
	return nil
}
