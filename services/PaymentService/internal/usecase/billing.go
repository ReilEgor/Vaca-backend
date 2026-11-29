// Package usecase implements plans, subscriptions, charges and refunds.
package usecase

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/ReilEgor/Vaca/services/PaymentService/internal/domain"
)

const (
	freePlan       = "default"
	day            = 24 * time.Hour
	maxGrantDays   = 365
	maxPageSize    = 100
	defaultPage    = 20
	maxFailedTries = 3
	reminderBefore = 3 * day
	// renewalGrace keeps the tier in the UserService while a renewal is being retried.
	renewalGrace = maxFailedTries * day
)

var (
	planCodePattern = regexp.MustCompile(`^[a-z0-9_-]{2,32}$`)
	last4Pattern    = regexp.MustCompile(`^[0-9]{4}$`)
	currencyPattern = regexp.MustCompile(`^[A-Z]{3}$`)
)

// Billing implements domain.Billing and the renewal jobs.
type Billing struct {
	repo      domain.Repository
	gateway   domain.Gateway
	accounts  domain.Accounts
	reminders domain.Reminders
	checkouts domain.Checkouts
	now       func() time.Time
	logger    *slog.Logger
}

// NewBilling builds the use case.
func NewBilling(
	repo domain.Repository, gateway domain.Gateway, accounts domain.Accounts, reminders domain.Reminders,
) *Billing {
	return &Billing{
		repo: repo, gateway: gateway, accounts: accounts, reminders: reminders,
		now:    time.Now,
		logger: slog.With(slog.String("component", "billing")),
	}
}

// Plans lists the tariff plans.
func (b *Billing) Plans(ctx context.Context, includeInactive bool) ([]domain.Plan, error) {
	plans, err := b.repo.ListPlans(ctx, includeInactive)
	if err != nil {
		return nil, fmt.Errorf("list plans: %w", err)
	}
	return plans, nil
}

// SavePlan creates or edits a plan (admin).
func (b *Billing) SavePlan(ctx context.Context, p domain.Plan) error {
	if err := validatePlan(p); err != nil {
		return err
	}
	if p.Features == nil {
		p.Features = []string{}
	}
	if err := b.repo.SavePlan(ctx, p); err != nil {
		return fmt.Errorf("save plan: %w", err)
	}
	return nil
}

func validatePlan(p domain.Plan) error {
	checks := []struct {
		bad    bool
		reason string
	}{
		{
			!planCodePattern.MatchString(p.Code) || strings.TrimSpace(p.Name) == "",
			"a code (a-z, 0-9, _ -) and a name are required",
		},
		{p.Tier != domain.TierDefault && p.Tier != domain.TierPro, "tier must be default or pro"},
		{
			p.PriceCents < 0 || p.TrialDays < 0 || !currencyPattern.MatchString(p.Currency),
			"bad price, trial or currency",
		},
		{p.PriceCents > 0 && p.PeriodDays <= 0, "a paid plan needs a period"},
		{
			p.Code == freePlan && (p.PriceCents != 0 || !p.Active || p.Tier != domain.TierDefault),
			"the default plan stays free and active",
		},
	}
	for _, c := range checks {
		if c.bad {
			return fmt.Errorf("%w: %s", domain.ErrInvalidInput, c.reason)
		}
	}
	return nil
}

// DeletePlan withdraws a plan from sale; existing subscribers keep it until the period ends.
func (b *Billing) DeletePlan(ctx context.Context, code string) error {
	if code == freePlan {
		return fmt.Errorf("%w: the default plan cannot be deleted", domain.ErrInvalidInput)
	}
	if err := b.repo.DeactivatePlan(ctx, code); err != nil {
		return fmt.Errorf("delete plan: %w", err)
	}
	return nil
}

// Methods lists the payment methods of the user.
func (b *Billing) Methods(ctx context.Context, userID string) ([]domain.PaymentMethod, error) {
	methods, err := b.repo.ListMethods(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("list methods: %w", err)
	}
	return methods, nil
}

// AddMethod stores a tokenized card.
func (b *Billing) AddMethod(ctx context.Context, m domain.PaymentMethod) (*domain.PaymentMethod, error) {
	hosted, _, err := b.mode(ctx)
	if err != nil {
		return nil, err
	}
	if hosted || liqpayCard(m.Token) {
		return nil, fmt.Errorf("%w: cards are added on the payment page", domain.ErrInvalidInput)
	}
	now := b.now()
	expired := m.ExpYear < now.Year() || (m.ExpYear == now.Year() && m.ExpMonth < int(now.Month()))
	switch {
	case !strings.HasPrefix(m.Token, "tok_"):
		return nil, fmt.Errorf("%w: a gateway token (tok_...) is required", domain.ErrInvalidInput)
	case !last4Pattern.MatchString(m.Last4) || strings.TrimSpace(m.Brand) == "":
		return nil, fmt.Errorf("%w: brand and the last 4 digits are required", domain.ErrInvalidInput)
	case m.ExpMonth < 1 || m.ExpMonth > 12 || expired:
		return nil, fmt.Errorf("%w: the card is expired or the date is wrong", domain.ErrInvalidInput)
	}
	stored, err := b.repo.AddMethod(ctx, m)
	if err != nil {
		return nil, fmt.Errorf("add method: %w", err)
	}
	return stored, nil
}

// SetDefaultMethod chooses the card used for renewals.
func (b *Billing) SetDefaultMethod(ctx context.Context, userID string, id int64) error {
	if err := b.repo.SetDefaultMethod(ctx, userID, id); err != nil {
		return fmt.Errorf("set default method: %w", err)
	}
	return nil
}

// DeleteMethod removes a card.
func (b *Billing) DeleteMethod(ctx context.Context, userID string, id int64) error {
	if err := b.repo.DeleteMethod(ctx, userID, id); err != nil {
		return fmt.Errorf("delete method: %w", err)
	}
	return nil
}

// Subscription returns the subscription; a user without one is on the free default plan.
func (b *Billing) Subscription(ctx context.Context, userID string) (*domain.Subscription, error) {
	s, err := b.repo.GetSubscription(ctx, userID)
	if errors.Is(err, domain.ErrNotFound) {
		return &domain.Subscription{
			UserID: userID, PlanCode: freePlan, Tier: domain.TierDefault, Status: domain.StatusActive, Synced: true,
		}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get subscription: %w", err)
	}
	return s, nil
}

// Subscribe moves the user to a plan, either by starting the trial or by charging the default card.
func (b *Billing) Subscribe(
	ctx context.Context, userID, planCode string, trial bool,
) (*domain.Subscription, error) {
	plan, err := b.repo.GetPlan(ctx, planCode)
	if err != nil {
		return nil, fmt.Errorf("get plan: %w", err)
	}
	if !plan.Active {
		return nil, fmt.Errorf("%w: the plan is not on sale", domain.ErrInvalidInput)
	}
	if plan.PriceCents == 0 {
		return b.CancelAutoRenew(ctx, userID)
	}

	var result *domain.Subscription
	err = b.repo.WithUserLock(ctx, userID, func(ctx context.Context) error {
		var lockedErr error
		result, lockedErr = b.subscribeLocked(ctx, userID, *plan, trial)
		return lockedErr
	})
	if err != nil {
		return nil, fmt.Errorf("subscribe: %w", err)
	}
	b.sync(ctx, *result)
	return result, nil
}

// subscribeLocked runs under the user lock.
func (b *Billing) subscribeLocked(
	ctx context.Context, userID string, plan domain.Plan, trial bool,
) (*domain.Subscription, error) {
	current, err := b.Subscription(ctx, userID)
	if err != nil {
		return nil, err
	}
	samePaid := current.PlanCode == plan.Code &&
		(current.Status == domain.StatusActive || current.Status == domain.StatusTrialing)
	if samePaid && current.AutoRenew {
		return nil, fmt.Errorf("%w: already subscribed to this plan", domain.ErrConflict)
	}
	method, err := b.defaultMethod(ctx, userID)
	if err != nil {
		return nil, err
	}
	// A user who resumes the same plan before it ends only switches the renewal back on.
	if samePaid && current.PeriodEnd.After(b.now()) {
		current.AutoRenew, current.Synced = true, false
		return current, b.save(ctx, *current)
	}
	next := domain.Subscription{
		UserID: userID, PlanCode: plan.Code, Tier: plan.Tier, AutoRenew: true, TrialUsed: current.TrialUsed,
	}
	if trial {
		if plan.TrialDays == 0 || current.TrialUsed {
			return nil, fmt.Errorf("%w: the trial is not available", domain.ErrConflict)
		}
		next.Status, next.TrialUsed = domain.StatusTrialing, true
		next.PeriodEnd = b.now().Add(time.Duration(plan.TrialDays) * day)
		return &next, b.save(ctx, next)
	}
	next.Status = domain.StatusActive
	next.PeriodEnd = b.now().Add(time.Duration(plan.PeriodDays) * day)
	// The key changes with the minute, so a double click is charged once.
	key := "subscribe:" + userID + ":" + plan.Code + ":" + b.now().UTC().Format("200601021504")
	return &next, b.charge(ctx, userID, plan, method.Token, key, next)
}

func liqpayCard(token string) bool { return strings.HasPrefix(token, domain.LiqPayTokenPrefix) }

func (b *Billing) defaultMethod(ctx context.Context, userID string) (*domain.PaymentMethod, error) {
	methods, err := b.repo.ListMethods(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("list methods: %w", err)
	}
	hosted, _, err := b.mode(ctx)
	if err != nil {
		return nil, err
	}
	for _, m := range methods {
		// A card of another provider cannot be charged, and a sandbox one must not pay for anything real.
		if m.IsDefault && liqpayCard(m.Token) == hosted {
			return &m, nil
		}
	}
	return nil, domain.ErrNoPaymentMethod
}

func (b *Billing) save(ctx context.Context, s domain.Subscription) error {
	if err := b.repo.SaveSubscription(ctx, s); err != nil {
		return fmt.Errorf("save subscription: %w", err)
	}
	return nil
}

// charge records a pending transaction, asks the gateway and stores the outcome together with the
// subscription. A repeated key returns the stored outcome without charging again.
func (b *Billing) charge(
	ctx context.Context, userID string, plan domain.Plan, token, key string, next domain.Subscription,
) error {
	tx, created, err := b.repo.BeginTransaction(ctx, domain.Transaction{
		UserID: userID, PlanCode: plan.Code, AmountCents: plan.PriceCents, Currency: plan.Currency,
		Kind: domain.KindCharge, Status: domain.TxPending, IdempotencyKey: key,
	})
	if err != nil {
		return fmt.Errorf("begin transaction: %w", err)
	}
	if !created && tx.Status != domain.TxPending {
		if tx.Status == domain.TxSucceeded {
			return nil
		}
		return domain.ErrPaymentDeclined
	}
	// A pending transaction left by a crash is retried with the same key, which the gateway deduplicates.
	ref, err := b.gateway.Charge(ctx, token, tx.AmountCents, tx.Currency, key)
	if errors.Is(err, domain.ErrPaymentDeclined) {
		tx.Status, tx.Error = domain.TxFailed, err.Error()
		if finishErr := b.repo.FinishTransaction(ctx, *tx, nil); finishErr != nil {
			return fmt.Errorf("record decline: %w", finishErr)
		}
		return domain.ErrPaymentDeclined
	}
	if err != nil {
		return fmt.Errorf("%w: %w", domain.ErrGatewayUnhandled, err)
	}
	tx.Status, tx.GatewayRef = domain.TxSucceeded, ref
	if err = b.repo.FinishTransaction(ctx, *tx, &next); err != nil {
		return fmt.Errorf("record charge: %w", err)
	}
	return nil
}

// CancelAutoRenew stops future charges; access stays until the paid period ends.
func (b *Billing) CancelAutoRenew(ctx context.Context, userID string) (*domain.Subscription, error) {
	var result *domain.Subscription
	err := b.repo.WithUserLock(ctx, userID, func(ctx context.Context) error {
		s, err := b.Subscription(ctx, userID)
		if err != nil {
			return err
		}
		result = s
		if !s.AutoRenew {
			return nil
		}
		s.AutoRenew, s.Synced = false, false
		return b.save(ctx, *s)
	})
	if err != nil {
		return nil, fmt.Errorf("cancel renewal: %w", err)
	}
	b.sync(ctx, *result)
	return result, nil
}

// Transactions returns the payment history of a user.
func (b *Billing) Transactions(
	ctx context.Context, userID string, limit, offset int,
) ([]domain.Transaction, int64, error) {
	if limit <= 0 {
		limit = defaultPage
	}
	items, total, err := b.repo.ListTransactions(ctx, userID, min(limit, maxPageSize), max(offset, 0))
	if err != nil {
		return nil, 0, fmt.Errorf("list transactions: %w", err)
	}
	return items, total, nil
}

// Receipt returns a successful transaction of the user; foreign ones look missing.
func (b *Billing) Receipt(ctx context.Context, userID string, id int64) (*domain.Transaction, error) {
	t, err := b.repo.GetTransaction(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("get transaction: %w", err)
	}
	if t.UserID != userID || t.Status != domain.TxSucceeded {
		return nil, domain.ErrNotFound
	}
	return t, nil
}

// GrantPremium gives temporary pro access, e.g. to settle a complaint (manager).
func (b *Billing) GrantPremium(ctx context.Context, userID string, days int) (*domain.Subscription, error) {
	if userID == "" || days < 1 || days > maxGrantDays {
		return nil, fmt.Errorf("%w: days must be between 1 and %d", domain.ErrInvalidInput, maxGrantDays)
	}
	var result *domain.Subscription
	err := b.repo.WithUserLock(ctx, userID, func(ctx context.Context) error {
		s, err := b.Subscription(ctx, userID)
		if err != nil {
			return err
		}
		from := b.now()
		if s.Live() && s.Tier == domain.TierPro && s.PeriodEnd.After(from) {
			from = s.PeriodEnd // extend what the user already has
		} else {
			s.PlanCode, s.Tier, s.AutoRenew, s.Status = domain.TierPro, domain.TierPro, false, domain.StatusActive
		}
		s.PeriodEnd = from.Add(time.Duration(days) * day)
		s.Synced = false
		result = s
		return b.save(ctx, *s)
	})
	if err != nil {
		return nil, fmt.Errorf("grant premium: %w", err)
	}
	b.sync(ctx, *result)
	return result, nil
}

// Refund returns the money of a charge and ends the access it paid for (manager).
func (b *Billing) Refund(ctx context.Context, txID int64) (*domain.Transaction, error) {
	original, err := b.repo.GetTransaction(ctx, txID)
	if err != nil {
		return nil, fmt.Errorf("get transaction: %w", err)
	}
	if original.Kind != domain.KindCharge || original.Status != domain.TxSucceeded {
		return nil, fmt.Errorf("%w: only a successful charge can be refunded", domain.ErrConflict)
	}
	var (
		refund *domain.Transaction
		ended  *domain.Subscription
	)
	err = b.repo.WithUserLock(ctx, original.UserID, func(ctx context.Context) error {
		key := "refund:" + strconv.FormatInt(original.ID, 10)
		tx, created, beginErr := b.repo.BeginTransaction(ctx, domain.Transaction{
			UserID: original.UserID, PlanCode: original.PlanCode, AmountCents: original.AmountCents,
			Currency: original.Currency, Kind: domain.KindRefund, Status: domain.TxPending,
			IdempotencyKey: key, RefundOf: &original.ID,
		})
		if beginErr != nil {
			return fmt.Errorf("begin refund: %w", beginErr)
		}
		if !created && tx.Status == domain.TxSucceeded {
			return fmt.Errorf("%w: already refunded", domain.ErrConflict)
		}
		ref, gwErr := b.gateway.Refund(ctx, original.GatewayRef, original.AmountCents, key)
		if gwErr != nil {
			return fmt.Errorf("%w: %w", domain.ErrGatewayUnhandled, gwErr)
		}
		tx.Status, tx.GatewayRef, tx.Error = domain.TxSucceeded, ref, ""

		s, subErr := b.Subscription(ctx, original.UserID)
		if subErr != nil {
			return subErr
		}
		if s.Live() && s.PlanCode == original.PlanCode {
			expire(s, b.now())
			ended = s
		}
		if finishErr := b.repo.FinishTransaction(ctx, *tx, ended); finishErr != nil {
			return fmt.Errorf("record refund: %w", finishErr)
		}
		refund = tx
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("refund: %w", err)
	}
	if ended != nil {
		b.sync(ctx, *ended)
	}
	return refund, nil
}

// Stats returns the financial summary (admin).
func (b *Billing) Stats(ctx context.Context) (domain.Stats, error) {
	s, err := b.repo.Stats(ctx)
	if err != nil {
		return domain.Stats{}, fmt.Errorf("stats: %w", err)
	}
	return s, nil
}

func expire(s *domain.Subscription, now time.Time) {
	s.PlanCode, s.Tier, s.Status = freePlan, domain.TierDefault, domain.StatusExpired
	s.AutoRenew, s.PeriodEnd, s.Synced, s.FailedAttempts = false, now, false, 0
}

// sync tells the UserService the tier. A failure is only logged: the row stays unsynced
// and the scheduler retries it.
func (b *Billing) sync(ctx context.Context, s domain.Subscription) {
	if s.Synced {
		return
	}
	var expiresAt *time.Time
	if s.Tier == domain.TierPro && s.Live() {
		until := s.PeriodEnd
		if s.AutoRenew {
			until = until.Add(renewalGrace)
		}
		expiresAt = &until
	}
	tier := s.Tier
	if expiresAt == nil || !expiresAt.After(b.now()) {
		tier, expiresAt = domain.TierDefault, nil
	}
	if err := b.accounts.SetPlan(ctx, s.UserID, tier, expiresAt); err != nil {
		b.logger.Warn("plan sync failed, will retry", slog.String("user_id", s.UserID), slog.Any("error", err))
		return
	}
	s.Synced = true
	if err := b.repo.SaveSubscription(ctx, s); err != nil {
		b.logger.Warn("cannot mark the plan synced", slog.String("user_id", s.UserID), slog.Any("error", err))
	}
}
