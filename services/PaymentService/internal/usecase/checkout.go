package usecase

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"time"

	"github.com/ReilEgor/Vaca/services/PaymentService/internal/domain"
)

const (
	// holdCents is blocked to verify a card and released right after.
	holdCents       = 100
	defaultCurrency = "USD"
	// checkoutLifetime is how long an unpaid order is still asked about.
	checkoutLifetime = day
	orderBytes       = 16
)

// WithCheckouts connects a provider with its own payment page.
func (b *Billing) WithCheckouts(provider domain.Checkouts) *Billing {
	b.checkouts = provider
	return b
}

func (b *Billing) mode(ctx context.Context) (bool, bool, error) {
	if b.checkouts == nil {
		return false, true, nil
	}
	selected, enabled, err := b.checkouts.Mode(ctx)
	if err != nil {
		return false, false, fmt.Errorf("payment provider: %w", err)
	}
	return selected, enabled, nil
}

// Provider names the provider that takes new payments.
func (b *Billing) Provider(ctx context.Context) (string, error) {
	hosted, _, err := b.mode(ctx)
	if err != nil {
		return "", err
	}
	if hosted {
		return domain.ProviderLiqPay, nil
	}
	return domain.ProviderSandbox, nil
}

// StartCheckout creates an order to be paid on the page of the provider. Without a plan it only
// adds a card; with a trial the money is blocked and released, which proves the card works.
func (b *Billing) StartCheckout(
	ctx context.Context, userID, planCode string, trial bool,
) (*domain.CheckoutForm, error) {
	hosted, enabled, err := b.mode(ctx)
	if err != nil {
		return nil, err
	}
	if !hosted || !enabled {
		return nil, fmt.Errorf("%w: the payment page is not available", domain.ErrConflict)
	}
	order := domain.Checkout{
		UserID: userID, PlanCode: planCode, Trial: trial && planCode != "",
		AmountCents: holdCents, Currency: defaultCurrency, Status: domain.CheckoutPending, CreatedAt: b.now(),
	}
	if planCode != "" {
		if err = b.price(ctx, &order); err != nil {
			return nil, err
		}
	}
	random := make([]byte, orderBytes)
	if _, err = rand.Read(random); err != nil {
		return nil, fmt.Errorf("order id: %w", err)
	}
	order.OrderID = "vaca-" + hex.EncodeToString(random)
	if err = b.repo.SaveCheckout(ctx, order); err != nil {
		return nil, fmt.Errorf("save checkout: %w", err)
	}
	form, err := b.checkouts.Form(ctx, order)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", domain.ErrGatewayUnhandled, err)
	}
	return form, nil
}

// price checks that the user may buy the plan and sets the amount of the order.
func (b *Billing) price(ctx context.Context, order *domain.Checkout) error {
	plan, err := b.repo.GetPlan(ctx, order.PlanCode)
	if err != nil {
		return fmt.Errorf("get plan: %w", err)
	}
	if !plan.Active || plan.PriceCents == 0 {
		return fmt.Errorf("%w: the plan is not on sale", domain.ErrInvalidInput)
	}
	current, err := b.Subscription(ctx, order.UserID)
	if err != nil {
		return err
	}
	if current.PlanCode == plan.Code && current.AutoRenew && current.Status != domain.StatusPastDue {
		return fmt.Errorf("%w: already subscribed to this plan", domain.ErrConflict)
	}
	order.Currency = plan.Currency
	if !order.Trial {
		order.AmountCents = plan.PriceCents
		return nil
	}
	if plan.TrialDays == 0 || current.TrialUsed {
		return fmt.Errorf("%w: the trial is not available", domain.ErrConflict)
	}
	return nil
}

// Callback handles a notification of the provider; only a signed one changes anything.
func (b *Billing) Callback(ctx context.Context, data, signature string) error {
	if b.checkouts == nil {
		return domain.ErrNotFound
	}
	result, err := b.checkouts.Verify(ctx, data, signature)
	if err != nil {
		return fmt.Errorf("verify callback: %w", err)
	}
	return b.apply(ctx, *result)
}

// ConfirmCheckout asks the provider about an order of the user, for when the customer is back before
// the callback or the service has no public address.
func (b *Billing) ConfirmCheckout(ctx context.Context, userID, orderID string) (*domain.Checkout, error) {
	order, err := b.repo.GetCheckout(ctx, orderID)
	if err != nil {
		return nil, fmt.Errorf("get checkout: %w", err)
	}
	if order.UserID != userID {
		return nil, domain.ErrNotFound
	}
	if order.Status != domain.CheckoutPending || b.checkouts == nil {
		return order, nil
	}
	if err = b.refresh(ctx, orderID); err != nil {
		return nil, err
	}
	order, err = b.repo.GetCheckout(ctx, orderID)
	if err != nil {
		return nil, fmt.Errorf("get checkout: %w", err)
	}
	return order, nil
}

func (b *Billing) refresh(ctx context.Context, orderID string) error {
	result, err := b.checkouts.Status(ctx, orderID)
	if err != nil {
		return fmt.Errorf("%w: %w", domain.ErrGatewayUnhandled, err)
	}
	return b.apply(ctx, *result)
}

// checkPending asks about the recent unpaid orders.
func (b *Billing) checkPending(ctx context.Context) error {
	if b.checkouts == nil {
		return nil
	}
	hosted, _, err := b.mode(ctx)
	if err != nil || !hosted {
		return err
	}
	orders, err := b.repo.PendingCheckouts(ctx, b.now().Add(-checkoutLifetime), jobBatch)
	if err != nil {
		return fmt.Errorf("list checkouts: %w", err)
	}
	var errs []error
	for _, order := range orders {
		if err = b.refresh(ctx, order.OrderID); err != nil {
			errs = append(errs, fmt.Errorf("checkout %s: %w", order.OrderID, err))
		}
	}
	return errors.Join(errs...)
}

// apply changes the billing data to match the answer of the provider. The same answer may arrive
// many times: from the callback, from the returning customer and from the scheduler.
func (b *Billing) apply(ctx context.Context, result domain.PaymentResult) error {
	if result.State == domain.PaymentPending {
		return nil
	}
	found, err := b.repo.GetCheckout(ctx, result.OrderID)
	if errors.Is(err, domain.ErrNotFound) {
		return nil // a renewal, whose outcome is already known from the charge itself
	}
	if err != nil {
		return fmt.Errorf("get checkout: %w", err)
	}
	var (
		changed *domain.Subscription
		release bool
	)
	err = b.repo.WithUserLock(ctx, found.UserID, func(ctx context.Context) error {
		var lockedErr error
		changed, release, lockedErr = b.applyLocked(ctx, result)
		return lockedErr
	})
	if err != nil {
		return fmt.Errorf("apply payment: %w", err)
	}
	if changed != nil {
		b.sync(ctx, *changed)
	}
	if release {
		_, err = b.gateway.Refund(ctx, result.Reference, result.AmountCents, "release:"+result.OrderID)
		if err != nil {
			b.logger.Warn("cannot release the verification hold",
				slog.String("order", result.OrderID), slog.Any("error", err))
		}
	}
	return nil
}

// applyLocked runs under the user lock. It returns the changed subscription and whether a
// verification hold has to be released.
func (b *Billing) applyLocked(
	ctx context.Context, result domain.PaymentResult,
) (*domain.Subscription, bool, error) {
	order, err := b.repo.GetCheckout(ctx, result.OrderID)
	if err != nil {
		return nil, false, fmt.Errorf("get checkout: %w", err)
	}
	switch {
	case result.State == domain.PaymentPaid && order.Status != domain.CheckoutPaid:
		changed, paidErr := b.paid(ctx, *order, result)
		return changed, paidErr == nil && order.Hold(), paidErr
	case result.State == domain.PaymentFailed && order.Status == domain.CheckoutPending:
		return nil, false, b.declined(ctx, *order, result.Reason)
	case result.State == domain.PaymentReversed && order.Status == domain.CheckoutPaid && !order.Hold():
		changed, reverseErr := b.reversed(ctx, *order, result.Reference)
		return changed, false, reverseErr
	}
	return nil, false, nil
}

// paid runs under the user lock. Each step can be repeated after a crash.
func (b *Billing) paid(
	ctx context.Context, order domain.Checkout, result domain.PaymentResult,
) (*domain.Subscription, error) {
	if result.AmountCents != order.AmountCents || result.Currency != order.Currency {
		return nil, fmt.Errorf("%w: the paid amount does not match the order", domain.ErrInvalidInput)
	}
	if result.Card != nil {
		if err := b.keepCard(ctx, order.UserID, *result.Card); err != nil {
			return nil, err
		}
	}
	var changed *domain.Subscription
	if order.PlanCode != "" {
		var err error
		if changed, err = b.activate(ctx, order, result); err != nil {
			return nil, err
		}
	}
	order.Status = domain.CheckoutPaid
	if err := b.repo.SaveCheckout(ctx, order); err != nil {
		return nil, fmt.Errorf("save checkout: %w", err)
	}
	return changed, nil
}

func (b *Billing) keepCard(ctx context.Context, userID string, card domain.PaymentMethod) error {
	methods, err := b.repo.ListMethods(ctx, userID)
	if err != nil {
		return fmt.Errorf("list methods: %w", err)
	}
	for _, m := range methods {
		if m.Token == card.Token {
			return nil
		}
	}
	card.UserID = userID
	if _, err = b.repo.AddMethod(ctx, card); err != nil {
		return fmt.Errorf("add method: %w", err)
	}
	return nil
}

// activate gives the user what the order paid for. Without a card token nothing can be renewed.
func (b *Billing) activate(
	ctx context.Context, order domain.Checkout, result domain.PaymentResult,
) (*domain.Subscription, error) {
	plan, err := b.repo.GetPlan(ctx, order.PlanCode)
	if err != nil {
		return nil, fmt.Errorf("get plan: %w", err)
	}
	current, err := b.Subscription(ctx, order.UserID)
	if err != nil {
		return nil, err
	}
	next := domain.Subscription{
		UserID: order.UserID, PlanCode: plan.Code, Tier: plan.Tier, Status: domain.StatusActive,
		AutoRenew: result.Card != nil, TrialUsed: current.TrialUsed,
	}
	if order.Trial {
		if current.TrialUsed || plan.TrialDays == 0 {
			return nil, nil
		}
		next.Status, next.TrialUsed = domain.StatusTrialing, true
		next.PeriodEnd = b.now().Add(time.Duration(plan.TrialDays) * day)
		return &next, b.save(ctx, next)
	}
	from := b.now()
	if current.Live() && current.PlanCode == plan.Code && current.PeriodEnd.After(from) {
		from = current.PeriodEnd // nothing already paid for is lost
	}
	next.PeriodEnd = from.Add(time.Duration(plan.PeriodDays) * day)

	tx, created, err := b.repo.BeginTransaction(ctx, domain.Transaction{
		UserID: order.UserID, PlanCode: plan.Code, AmountCents: order.AmountCents, Currency: order.Currency,
		Kind: domain.KindCharge, Status: domain.TxPending, IdempotencyKey: "checkout:" + order.OrderID,
	})
	if err != nil {
		return nil, fmt.Errorf("begin transaction: %w", err)
	}
	if !created && tx.Status == domain.TxSucceeded {
		return nil, nil
	}
	tx.Status, tx.GatewayRef, tx.Error = domain.TxSucceeded, result.Reference, ""
	if err = b.repo.FinishTransaction(ctx, *tx, &next); err != nil {
		return nil, fmt.Errorf("record charge: %w", err)
	}
	return &next, nil
}

// declined closes the order and keeps the failed payment in the history.
func (b *Billing) declined(ctx context.Context, order domain.Checkout, reason string) error {
	if !order.Hold() {
		tx, _, err := b.repo.BeginTransaction(ctx, domain.Transaction{
			UserID: order.UserID, PlanCode: order.PlanCode, AmountCents: order.AmountCents,
			Currency: order.Currency, Kind: domain.KindCharge, Status: domain.TxPending,
			IdempotencyKey: "declined:" + order.OrderID,
		})
		if err != nil {
			return fmt.Errorf("begin transaction: %w", err)
		}
		tx.Status, tx.Error = domain.TxFailed, reason
		if err = b.repo.FinishTransaction(ctx, *tx, nil); err != nil {
			return fmt.Errorf("record decline: %w", err)
		}
	}
	order.Status = domain.CheckoutFailed
	if err := b.repo.SaveCheckout(ctx, order); err != nil {
		return fmt.Errorf("save checkout: %w", err)
	}
	return nil
}

// reversed records money the provider returned on its own, for example from its merchant cabinet.
// A refund made by a manager, whole or partial, is already recorded and stays as it is.
func (b *Billing) reversed(
	ctx context.Context, order domain.Checkout, reference string,
) (*domain.Subscription, error) {
	charge, created, err := b.repo.BeginTransaction(ctx, domain.Transaction{
		UserID: order.UserID, PlanCode: order.PlanCode, AmountCents: order.AmountCents, Currency: order.Currency,
		Kind: domain.KindCharge, Status: domain.TxPending, IdempotencyKey: "checkout:" + order.OrderID,
	})
	if err != nil {
		return nil, fmt.Errorf("find the charge: %w", err)
	}
	if created || charge.Status != domain.TxSucceeded {
		return nil, fmt.Errorf("%w: no successful charge to reverse", domain.ErrConflict)
	}
	refund, err := b.reversalOf(ctx, *charge)
	if err != nil || refund == nil {
		return nil, err
	}
	refund.Status, refund.GatewayRef = domain.TxSucceeded, reference
	var ended *domain.Subscription
	if refund.AmountCents >= charge.AmountCents {
		if ended, err = b.paidAccess(ctx, *charge); err != nil {
			return nil, err
		}
	}
	if err = b.repo.FinishTransaction(ctx, *refund, ended); err != nil {
		return nil, fmt.Errorf("record refund: %w", err)
	}
	return ended, nil
}

// reversalOf picks the refund a report of returned money belongs to: nil when a refund of the charge
// is already recorded, the unfinished one, or a new one of the whole charge.
func (b *Billing) reversalOf(ctx context.Context, charge domain.Transaction) (*domain.Transaction, error) {
	earlier, err := b.repo.Refunds(ctx, charge.ID)
	if err != nil {
		return nil, fmt.Errorf("earlier refunds: %w", err)
	}
	var pending *domain.Transaction
	for _, r := range earlier {
		switch r.Status {
		case domain.TxSucceeded:
			return nil, nil
		case domain.TxPending:
			pending = &r
		case domain.TxFailed:
		}
	}
	if pending != nil {
		return pending, nil
	}
	refund, _, err := b.repo.BeginTransaction(ctx, domain.Transaction{
		UserID: charge.UserID, PlanCode: charge.PlanCode, AmountCents: charge.AmountCents,
		Currency: charge.Currency, Kind: domain.KindRefund, Status: domain.TxPending,
		IdempotencyKey: "refund:" + strconv.FormatInt(charge.ID, 10), RefundOf: &charge.ID,
	})
	if err != nil {
		return nil, fmt.Errorf("begin refund: %w", err)
	}
	// a refused attempt of a manager is reused for the whole charge
	refund.AmountCents = charge.AmountCents
	return refund, nil
}
