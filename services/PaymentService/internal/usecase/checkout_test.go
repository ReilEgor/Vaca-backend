package usecase

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ReilEgor/Vaca/services/PaymentService/internal/domain"
)

func (m *memory) SaveCheckout(_ context.Context, c domain.Checkout) error {
	if m.checkouts == nil {
		m.checkouts = map[string]domain.Checkout{}
	}
	m.checkouts[c.OrderID] = c
	return nil
}

func (m *memory) GetCheckout(_ context.Context, id string) (*domain.Checkout, error) {
	c, ok := m.checkouts[id]
	if !ok {
		return nil, domain.ErrNotFound
	}
	return &c, nil
}

func (m *memory) PendingCheckouts(_ context.Context, since time.Time, _ int) ([]domain.Checkout, error) {
	var out []domain.Checkout
	for _, c := range m.checkouts {
		if c.Status == domain.CheckoutPending && c.CreatedAt.After(since) {
			out = append(out, c)
		}
	}
	return out, nil
}

// page is a fake hosted provider.
type page struct {
	hosted, enabled bool
	result          domain.PaymentResult
	err             error
}

func (p *page) Mode(context.Context) (bool, bool, error) { return p.hosted, p.enabled, nil }

func (p *page) Form(_ context.Context, c domain.Checkout) (*domain.CheckoutForm, error) {
	return &domain.CheckoutForm{OrderID: c.OrderID}, nil
}

func (p *page) Verify(context.Context, string, string) (*domain.PaymentResult, error) {
	return &p.result, p.err
}

func (p *page) Status(_ context.Context, id string) (*domain.PaymentResult, error) {
	r := p.result
	r.OrderID = id
	return &r, p.err
}

func hosted() (*world, *page) {
	w := newWorld()
	p := &page{hosted: true, enabled: true}
	w.WithCheckouts(p)
	return w, p
}

// answer makes the provider report the order as being in the state.
func (p *page) answer(w *world, orderID string, state domain.PaymentState) {
	c := w.repo.checkouts[orderID]
	p.result = domain.PaymentResult{
		OrderID: orderID, State: state, AmountCents: c.AmountCents, Currency: c.Currency,
		Reference: "lp_" + orderID,
		Card:      &domain.PaymentMethod{Token: "tok_lp_ip|card", Brand: "visa", Last4: "**42", IsDefault: true},
	}
}

func TestCheckout(t *testing.T) {
	ctx := context.Background()
	start := func(t *testing.T, w *world, plan string, trial bool) string {
		t.Helper()
		form, err := w.StartCheckout(ctx, "u", plan, trial)
		require.NoError(t, err)
		return form.OrderID
	}

	t.Run("a payment activates the plan once, however often it is reported", func(t *testing.T) {
		w, p := hosted()
		id := start(t, w, "pro", false)
		assert.EqualValues(t, 999, w.repo.checkouts[id].AmountCents)
		assert.Empty(t, w.repo.subs, "nothing before the money")
		p.answer(w, id, domain.PaymentPaid)

		require.NoError(t, w.Callback(ctx, "d", "s"))
		require.NoError(t, w.Callback(ctx, "d", "s"))
		_, err := w.ConfirmCheckout(ctx, "u", id)
		require.NoError(t, err)

		s := w.repo.subs["u"]
		assert.Equal(t, domain.StatusActive, s.Status)
		assert.True(t, s.AutoRenew)
		assert.Equal(t, w.clock.Add(30*day), s.PeriodEnd)
		assert.Len(t, w.repo.txs, 1)
		assert.Equal(t, "lp_"+id, w.repo.txs[0].GatewayRef)
		assert.Equal(t, "pro", w.acc.tier)
		assert.Zero(t, w.gw.refunds)
	})

	t.Run("a different amount or a forged callback changes nothing", func(t *testing.T) {
		w, p := hosted()
		id := start(t, w, "pro", false)
		p.answer(w, id, domain.PaymentPaid)
		p.result.AmountCents = 1

		require.ErrorIs(t, w.Callback(ctx, "d", "s"), domain.ErrInvalidInput)
		p.err = domain.ErrInvalidInput
		require.ErrorIs(t, w.Callback(ctx, "d", "forged"), domain.ErrInvalidInput)

		assert.Empty(t, w.repo.subs)
		assert.Equal(t, domain.CheckoutPending, w.repo.checkouts[id].Status)
	})

	t.Run("a trial blocks the money and releases it", func(t *testing.T) {
		w, p := hosted()
		id := start(t, w, "pro", true)
		assert.EqualValues(t, holdCents, w.repo.checkouts[id].AmountCents)
		p.answer(w, id, domain.PaymentPaid)

		require.NoError(t, w.Callback(ctx, "d", "s"))

		assert.Equal(t, domain.StatusTrialing, w.repo.subs["u"].Status)
		assert.Equal(t, 1, w.gw.refunds)
		assert.Empty(t, w.repo.txs, "a hold is not a payment")

		// the release is reported back as a reversal, which must not end the trial
		p.answer(w, id, domain.PaymentReversed)
		require.NoError(t, w.Callback(ctx, "d", "s"))
		assert.Equal(t, domain.StatusTrialing, w.repo.subs["u"].Status)
	})

	t.Run("without a card token the plan does not renew", func(t *testing.T) {
		w, p := hosted()
		id := start(t, w, "pro", false)
		p.answer(w, id, domain.PaymentPaid)
		p.result.Card = nil

		require.NoError(t, w.Callback(ctx, "d", "s"))

		assert.False(t, w.repo.subs["u"].AutoRenew)
	})

	t.Run("a decline is kept in the history, a later success still counts", func(t *testing.T) {
		w, p := hosted()
		id := start(t, w, "pro", false)
		p.answer(w, id, domain.PaymentFailed)

		require.NoError(t, w.Callback(ctx, "d", "s"))
		assert.Equal(t, domain.CheckoutFailed, w.repo.checkouts[id].Status)
		assert.Equal(t, domain.TxFailed, w.repo.txs[0].Status)

		p.answer(w, id, domain.PaymentPaid)
		require.NoError(t, w.Callback(ctx, "d", "s"))
		assert.Equal(t, domain.StatusActive, w.repo.subs["u"].Status)
	})

	t.Run("a reversal made at the provider takes the access away", func(t *testing.T) {
		w, p := hosted()
		id := start(t, w, "pro", false)
		p.answer(w, id, domain.PaymentPaid)
		require.NoError(t, w.Callback(ctx, "d", "s"))
		p.answer(w, id, domain.PaymentReversed)

		require.NoError(t, w.Callback(ctx, "d", "s"))
		require.NoError(t, w.Callback(ctx, "d", "s"))

		assert.Equal(t, domain.StatusExpired, w.repo.subs["u"].Status)
		assert.Equal(t, "default", w.acc.tier)
		assert.Equal(t, 1, slices.IndexFunc(w.repo.txs, func(x domain.Transaction) bool {
			return x.Kind == domain.KindRefund
		}))
		assert.Len(t, w.repo.txs, 2)
	})

	t.Run("the scheduler asks about unpaid orders for a day", func(t *testing.T) {
		w, p := hosted()
		id := start(t, w, "", false)
		p.answer(w, id, domain.PaymentPending)
		require.NoError(t, w.Tick(ctx))
		assert.Equal(t, domain.CheckoutPending, w.repo.checkouts[id].Status)

		p.answer(w, id, domain.PaymentPaid)
		require.NoError(t, w.Tick(ctx))
		assert.Equal(t, domain.CheckoutPaid, w.repo.checkouts[id].Status)
		assert.Empty(t, w.repo.subs, "adding a card subscribes to nothing")
	})

	t.Run("an order belongs to its user", func(t *testing.T) {
		w, _ := hosted()
		id := start(t, w, "pro", false)
		_, err := w.ConfirmCheckout(ctx, "other", id)
		require.ErrorIs(t, err, domain.ErrNotFound)
	})

	t.Run("sandbox cards pay for nothing on a real provider", func(t *testing.T) {
		w, _ := hosted()
		w.withCard()

		_, err := w.Subscribe(ctx, "u", "pro", true)
		require.ErrorIs(t, err, domain.ErrNoPaymentMethod)
		_, err = w.AddMethod(ctx, domain.PaymentMethod{Token: "tok_x"})
		require.ErrorIs(t, err, domain.ErrInvalidInput)
	})

	t.Run("a client cannot invent a provider card", func(t *testing.T) {
		_, err := newWorld().AddMethod(ctx, domain.PaymentMethod{Token: "tok_lp_x"})
		require.ErrorIs(t, err, domain.ErrInvalidInput)
	})

	t.Run("there is no payment page in the sandbox or while payments are off", func(t *testing.T) {
		w, p := hosted()
		p.enabled = false
		_, err := w.StartCheckout(ctx, "u", "pro", false)
		require.ErrorIs(t, err, domain.ErrConflict)
		p.hosted, p.enabled = false, true
		_, err = w.StartCheckout(ctx, "u", "pro", false)
		require.ErrorIs(t, err, domain.ErrConflict)

		name, err := w.Provider(ctx)
		require.NoError(t, err)
		assert.Equal(t, domain.ProviderSandbox, name)
		require.ErrorIs(t, newWorld().Callback(ctx, "d", "s"), domain.ErrNotFound)
	})

	t.Run("an unreachable provider is reported", func(t *testing.T) {
		w, p := hosted()
		id := start(t, w, "pro", false)
		p.err = errors.New("timeout")
		_, err := w.ConfirmCheckout(ctx, "u", id)
		require.ErrorIs(t, err, domain.ErrGatewayUnhandled)
	})
}
