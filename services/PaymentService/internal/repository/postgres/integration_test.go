//go:build integration

package postgres

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"

	tcpostgres "github.com/testcontainers/testcontainers-go/modules/postgres"

	"github.com/ReilEgor/Vaca/services/PaymentService/internal/domain"
)

func newTestRepo(t *testing.T) *Repository {
	t.Helper()
	ctx := context.Background()
	container, err := tcpostgres.Run(ctx, "postgres:16-alpine",
		tcpostgres.WithDatabase("b"), tcpostgres.WithUsername("test"), tcpostgres.WithPassword("test"),
		testcontainers.WithWaitStrategy(wait.ForLog("database system is ready to accept connections").
			WithOccurrence(2).WithStartupTimeout(60*time.Second)))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, container.Terminate(context.WithoutCancel(ctx))) })
	dsn, err := container.ConnectionString(ctx, "sslmode=disable")
	require.NoError(t, err)
	repo, cleanup, err := Open(ctx, dsn)
	require.NoError(t, err)
	t.Cleanup(cleanup)
	return repo
}

func TestCheckoutStorage(t *testing.T) {
	ctx := context.Background()
	repo := newTestRepo(t)
	created := time.Now().UTC().Truncate(time.Second)
	order := domain.Checkout{
		OrderID: "vaca-1", UserID: "u", PlanCode: "pro", AmountCents: 999, Currency: "USD",
		Status: domain.CheckoutPending, CreatedAt: created,
	}
	require.NoError(t, repo.SaveCheckout(ctx, order))

	pending, err := repo.PendingCheckouts(ctx, created.Add(-time.Hour), 10)
	require.NoError(t, err)
	require.Len(t, pending, 1)

	order.Status = domain.CheckoutPaid
	require.NoError(t, repo.SaveCheckout(ctx, order))
	got, err := repo.GetCheckout(ctx, "vaca-1")
	require.NoError(t, err)
	assert.Equal(t, domain.CheckoutPaid, got.Status)
	pending, err = repo.PendingCheckouts(ctx, created.Add(-time.Hour), 10)
	require.NoError(t, err)
	assert.Empty(t, pending)
	_, err = repo.GetCheckout(ctx, "missing")
	require.ErrorIs(t, err, domain.ErrNotFound)

	card, err := repo.AddMethod(
		ctx,
		domain.PaymentMethod{UserID: "u", Token: "tok_lp_ip|c", Brand: "visa", Last4: "**42"},
	)
	require.NoError(t, err)
	assert.True(t, card.Hosted)
}

func TestBillingStorage(t *testing.T) {
	repo := newTestRepo(t)
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Microsecond)

	plans, err := repo.ListPlans(ctx, false)
	require.NoError(t, err)
	require.Len(t, plans, 2, "seeded plans")
	assert.EqualValues(t, 999, plans[1].PriceCents)

	team := domain.Plan{
		Code: "team", Name: "Team", Tier: "pro", PriceCents: 5000, Currency: "USD", PeriodDays: 30,
		Features: []string{}, Active: true,
	}
	require.NoError(t, repo.SavePlan(ctx, team))
	require.NoError(t, repo.DeactivatePlan(ctx, "team"))
	all, err := repo.ListPlans(ctx, true)
	require.NoError(t, err)
	assert.Len(t, all, 3)
	require.ErrorIs(t, repo.DeactivatePlan(ctx, "none"), domain.ErrNotFound)
	_, err = repo.GetPlan(ctx, "none")
	require.ErrorIs(t, err, domain.ErrNotFound)

	card := domain.PaymentMethod{UserID: "u", Token: "tok_1", Brand: "visa", Last4: "4242", ExpMonth: 1, ExpYear: 2030}
	first, err := repo.AddMethod(ctx, card)
	require.NoError(t, err)
	assert.True(t, first.IsDefault, "the first card is the default")
	second, err := repo.AddMethod(ctx, card)
	require.NoError(t, err)
	assert.False(t, second.IsDefault)
	require.NoError(t, repo.SetDefaultMethod(ctx, "u", second.ID))
	require.ErrorIs(t, repo.SetDefaultMethod(ctx, "other", second.ID), domain.ErrNotFound)
	require.NoError(t, repo.DeleteMethod(ctx, "u", second.ID))
	methods, err := repo.ListMethods(ctx, "u")
	require.NoError(t, err)
	require.Len(t, methods, 1)
	assert.True(t, methods[0].IsDefault, "another card is promoted")

	_, err = repo.GetSubscription(ctx, "u")
	require.ErrorIs(t, err, domain.ErrNotFound)
	sub := domain.Subscription{
		UserID: "u", PlanCode: "pro", Tier: "pro", Status: domain.StatusActive, PeriodEnd: now,
		AutoRenew: true, NextAttempt: now,
	}
	require.NoError(t, repo.SaveSubscription(ctx, sub))
	for name, list := range map[string]func() ([]domain.Subscription, error){
		"due":      func() ([]domain.Subscription, error) { return repo.Due(ctx, now, 10) },
		"renewing": func() ([]domain.Subscription, error) { return repo.Renewing(ctx, now.Add(time.Hour), 10) },
		"unsynced": func() ([]domain.Subscription, error) { return repo.Unsynced(ctx, 10) },
	} {
		got, listErr := list()
		require.NoError(t, listErr, name)
		assert.Len(t, got, 1, name)
	}
	sub.RemindedFor, sub.Synced = &now, true
	require.NoError(t, repo.SaveSubscription(ctx, sub))
	reminded, err := repo.Renewing(ctx, now.Add(time.Hour), 10)
	require.NoError(t, err)
	assert.Empty(t, reminded)

	pending := domain.Transaction{
		UserID: "u", PlanCode: "pro", AmountCents: 999, Currency: "USD", Kind: domain.KindCharge,
		Status: domain.TxPending, IdempotencyKey: "k1",
	}
	tx, created, err := repo.BeginTransaction(ctx, pending)
	require.NoError(t, err)
	assert.True(t, created)
	same, created, err := repo.BeginTransaction(ctx, pending)
	require.NoError(t, err)
	assert.False(t, created)
	assert.Equal(t, tx.ID, same.ID)

	tx.Status, tx.GatewayRef = domain.TxSucceeded, "ch_1"
	sub.PeriodEnd = now.Add(time.Hour)
	require.NoError(t, repo.FinishTransaction(ctx, *tx, &sub))
	saved, err := repo.GetSubscription(ctx, "u")
	require.NoError(t, err)
	assert.True(t, sub.PeriodEnd.Equal(saved.PeriodEnd), "saved with the transaction")

	refund := pending
	refund.Kind, refund.IdempotencyKey, refund.RefundOf = domain.KindRefund, "r1", &tx.ID
	_, _, err = repo.BeginTransaction(ctx, refund)
	require.NoError(t, err)
	// parts of one charge, then an edited card
	refund.IdempotencyKey = "r2"
	partRefund, _, err := repo.BeginTransaction(ctx, refund)
	require.NoError(t, err, "a charge can be returned in parts")
	partRefund.Status, partRefund.AmountCents = domain.TxSucceeded, 300
	require.NoError(t, repo.FinishTransaction(ctx, *partRefund, nil))
	refunds, err := repo.Refunds(ctx, tx.ID)
	require.NoError(t, err)
	require.Len(t, refunds, 2)
	assert.EqualValues(t, 300, refunds[1].AmountCents)
	entries, _, err := repo.ListTransactions(ctx, "u", 10, 0)
	require.NoError(t, err)
	assert.EqualValues(t, 300, entries[len(entries)-1].RefundedCents, "only finished refunds count")

	editable, err := repo.AddMethod(ctx, domain.PaymentMethod{
		UserID: "editor", Token: "tok_e", Brand: "visa", Last4: "4242", ExpMonth: 1, ExpYear: 2030,
	})
	require.NoError(t, err)
	editable.UserID, editable.Label, editable.ExpMonth = "editor", "Work", 5
	renamed, err := repo.UpdateMethod(ctx, *editable)
	require.NoError(t, err)
	assert.Equal(t, "Work", renamed.Label)
	assert.Equal(t, 5, renamed.ExpMonth)
	editable.UserID = "someone else"
	_, err = repo.UpdateMethod(ctx, *editable)
	require.ErrorIs(t, err, domain.ErrNotFound)

	history, total, err := repo.ListTransactions(ctx, "u", 1, 0)
	require.NoError(t, err)
	assert.EqualValues(t, 3, total)
	assert.Len(t, history, 1)

	stats, err := repo.Stats(ctx)
	require.NoError(t, err)
	assert.EqualValues(t, 999, stats.ChargedCents)
	assert.EqualValues(t, 1, stats.ByPlan["pro"])

	boom := errors.New("boom")
	require.ErrorIs(t, repo.WithUserLock(ctx, "u", func(context.Context) error { return boom }), boom)
	require.NoError(t, repo.WithUserLock(ctx, "u", func(context.Context) error { return nil }), "lock released")
}
