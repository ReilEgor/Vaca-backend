package usecase

import (
	"context"
	"errors"
	"fmt"
	"strconv"

	"github.com/ReilEgor/Vaca/services/PaymentService/internal/domain"
)

// Refund returns the amount of a charge, or what is left of it when the amount is zero (manager).
// The access the charge paid for ends once everything is returned.
func (b *Billing) Refund(ctx context.Context, txID, amountCents int64) (*domain.Transaction, error) {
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
		var lockedErr error
		refund, ended, lockedErr = b.refundLocked(ctx, *original, amountCents)
		return lockedErr
	})
	if err != nil {
		return nil, fmt.Errorf("refund: %w", err)
	}
	if ended != nil {
		b.sync(ctx, *ended)
	}
	return refund, nil
}

// refundLocked runs under the user lock, so the parts of one charge never overlap.
func (b *Billing) refundLocked(
	ctx context.Context, original domain.Transaction, amount int64,
) (*domain.Transaction, *domain.Subscription, error) {
	tx, returned, err := b.beginRefund(ctx, original, amount)
	if err != nil {
		return nil, nil, err
	}
	ref, err := b.gateway.Refund(ctx, original.GatewayRef, tx.AmountCents, tx.IdempotencyKey)
	if err != nil {
		// After a refusal another amount may be tried. Without an answer the refund stays pending,
		// because the money may have moved: only the same amount can be repeated.
		if errors.Is(err, domain.ErrRefundRefused) {
			tx.Status, tx.Error = domain.TxFailed, err.Error()
			if finishErr := b.repo.FinishTransaction(ctx, *tx, nil); finishErr != nil {
				return nil, nil, fmt.Errorf("record the refusal: %w", finishErr)
			}
		}
		return nil, nil, fmt.Errorf("%w: %w", domain.ErrGatewayUnhandled, err)
	}
	tx.Status, tx.GatewayRef, tx.Error = domain.TxSucceeded, ref, ""

	var ended *domain.Subscription
	if returned+tx.AmountCents >= original.AmountCents {
		if ended, err = b.paidAccess(ctx, original); err != nil {
			return nil, nil, err
		}
	}
	if err = b.repo.FinishTransaction(ctx, *tx, ended); err != nil {
		return nil, nil, fmt.Errorf("record refund: %w", err)
	}
	return tx, ended, nil
}

// beginRefund records the intention to return the money and tells how much was returned before.
func (b *Billing) beginRefund(
	ctx context.Context, original domain.Transaction, amount int64,
) (*domain.Transaction, int64, error) {
	earlier, err := b.repo.Refunds(ctx, original.ID)
	if err != nil {
		return nil, 0, fmt.Errorf("earlier refunds: %w", err)
	}
	var returned int64
	for _, r := range earlier {
		if r.Status == domain.TxSucceeded {
			returned += r.AmountCents
		}
	}
	left := original.AmountCents - returned
	want := amount
	if want == 0 {
		want = left
	}
	switch {
	case left <= 0:
		return nil, 0, fmt.Errorf("%w: already refunded", domain.ErrConflict)
	case want < 0 || want > left:
		return nil, 0, fmt.Errorf("%w: at most %d cents can be refunded", domain.ErrInvalidInput, left)
	}
	// One key for every part: a repeated request finds the same transaction.
	key := "refund:" + strconv.FormatInt(original.ID, 10)
	if returned > 0 {
		key += ":" + strconv.FormatInt(returned, 10)
	}
	tx, created, err := b.repo.BeginTransaction(ctx, domain.Transaction{
		UserID: original.UserID, PlanCode: original.PlanCode, AmountCents: want, Currency: original.Currency,
		Kind: domain.KindRefund, Status: domain.TxPending, IdempotencyKey: key, RefundOf: &original.ID,
	})
	if err != nil {
		return nil, 0, fmt.Errorf("begin refund: %w", err)
	}
	switch {
	case created:
	case tx.Status == domain.TxFailed:
		tx.Status, tx.AmountCents, tx.Error = domain.TxPending, want, ""
		if err = b.repo.FinishTransaction(ctx, *tx, nil); err != nil {
			return nil, 0, fmt.Errorf("repeat refund: %w", err)
		}
	case tx.AmountCents != want:
		return nil, 0, fmt.Errorf("%w: an unfinished refund of %d cents has to be repeated first",
			domain.ErrConflict, tx.AmountCents)
	}
	return tx, returned, nil
}

// paidAccess ends the subscription the charge paid for, if it is still the current one.
func (b *Billing) paidAccess(ctx context.Context, charge domain.Transaction) (*domain.Subscription, error) {
	s, err := b.Subscription(ctx, charge.UserID)
	if err != nil {
		return nil, err
	}
	if !s.Live() || s.PlanCode != charge.PlanCode {
		return nil, nil
	}
	expire(s, b.now())
	return s, nil
}
