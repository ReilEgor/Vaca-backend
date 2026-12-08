package usecase

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ReilEgor/Vaca/services/PaymentService/internal/domain"
)

var start = time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)

// memory is an in-memory domain.Repository.
type memory struct {
	domain.Repository

	plans   map[string]domain.Plan
	methods []domain.PaymentMethod
	subs    map[string]domain.Subscription
	txs     []domain.Transaction

	checkouts map[string]domain.Checkout
}

func newMemory() *memory {
	return &memory{
		plans: map[string]domain.Plan{
			"default": {Code: "default", Tier: "default", Active: true},
			"pro": {
				Code: "pro", Tier: "pro", PriceCents: 999, Currency: "USD", PeriodDays: 30, TrialDays: 7, Active: true,
			},
			"old": {Code: "old", Tier: "pro", PriceCents: 1},
		},
		subs: map[string]domain.Subscription{},
	}
}

func (m *memory) GetPlan(_ context.Context, code string) (*domain.Plan, error) {
	p, ok := m.plans[code]
	if !ok {
		return nil, domain.ErrNotFound
	}
	return &p, nil
}

func (m *memory) SavePlan(_ context.Context, p domain.Plan) error { m.plans[p.Code] = p; return nil }

func (m *memory) ListMethods(context.Context, string) ([]domain.PaymentMethod, error) {
	return m.methods, nil
}

func (m *memory) AddMethod(_ context.Context, pm domain.PaymentMethod) (*domain.PaymentMethod, error) {
	m.methods = append(m.methods, pm)
	return &pm, nil
}

func (m *memory) WithUserLock(ctx context.Context, _ string, fn func(context.Context) error) error {
	return fn(ctx)
}

func (m *memory) GetSubscription(_ context.Context, id string) (*domain.Subscription, error) {
	s, ok := m.subs[id]
	if !ok {
		return nil, domain.ErrNotFound
	}
	return &s, nil
}

func (m *memory) SaveSubscription(_ context.Context, s domain.Subscription) error {
	m.subs[s.UserID] = s
	return nil
}

func (m *memory) filter(keep func(domain.Subscription) bool) ([]domain.Subscription, error) {
	var out []domain.Subscription
	for _, s := range m.subs {
		if keep(s) {
			out = append(out, s)
		}
	}
	return out, nil
}

func (m *memory) Due(_ context.Context, now time.Time, _ int) ([]domain.Subscription, error) {
	return m.filter(func(s domain.Subscription) bool {
		return s.Live() && !s.PeriodEnd.After(now) && !s.NextAttempt.After(now)
	})
}

func (m *memory) Renewing(_ context.Context, before time.Time, _ int) ([]domain.Subscription, error) {
	return m.filter(func(s domain.Subscription) bool {
		return s.Live() && s.AutoRenew && !s.PeriodEnd.After(before) &&
			(s.RemindedFor == nil || !s.RemindedFor.Equal(s.PeriodEnd))
	})
}

func (m *memory) Unsynced(context.Context, int) ([]domain.Subscription, error) {
	return m.filter(func(s domain.Subscription) bool { return !s.Synced })
}

func (m *memory) BeginTransaction(_ context.Context, t domain.Transaction) (*domain.Transaction, bool, error) {
	for _, existing := range m.txs {
		if existing.IdempotencyKey == t.IdempotencyKey {
			return &existing, false, nil
		}
	}
	t.ID = int64(len(m.txs) + 1)
	m.txs = append(m.txs, t)
	return &t, true, nil
}

func (m *memory) FinishTransaction(_ context.Context, t domain.Transaction, s *domain.Subscription) error {
	m.txs[t.ID-1] = t
	if s != nil {
		m.subs[s.UserID] = *s
	}
	return nil
}

func (m *memory) Refunds(_ context.Context, chargeID int64) ([]domain.Transaction, error) {
	var out []domain.Transaction
	for _, tx := range m.txs {
		if tx.RefundOf != nil && *tx.RefundOf == chargeID {
			out = append(out, tx)
		}
	}
	return out, nil
}

func (m *memory) UpdateMethod(_ context.Context, pm domain.PaymentMethod) (*domain.PaymentMethod, error) {
	for i := range m.methods {
		if m.methods[i].ID == pm.ID {
			m.methods[i] = pm
		}
	}
	return &pm, nil
}

func (m *memory) GetTransaction(_ context.Context, id int64) (*domain.Transaction, error) {
	if id < 1 || int(id) > len(m.txs) {
		return nil, domain.ErrNotFound
	}
	t := m.txs[id-1]
	return &t, nil
}

type gateway struct {
	err     error
	charges int
	refunds int
}

func (g *gateway) Charge(context.Context, string, int64, string, string) (string, error) {
	if g.err != nil {
		return "", g.err
	}
	g.charges++
	return "ch_1", nil
}

func (g *gateway) Refund(context.Context, string, int64, string) (string, error) {
	if g.err != nil {
		return "", g.err
	}
	g.refunds++
	return "re_1", nil
}

type accounts struct {
	err   error
	tier  string
	until *time.Time
}

func (a *accounts) SetPlan(_ context.Context, _, tier string, until *time.Time) error {
	if a.err == nil {
		a.tier, a.until = tier, until
	}
	return a.err
}

type reminders struct{ keys []string }

func (r *reminders) Notify(_ context.Context, _, key, _, _ string) error {
	r.keys = append(r.keys, key)
	return nil
}

type world struct {
	*Billing

	repo  *memory
	gw    *gateway
	acc   *accounts
	notes *reminders
	clock time.Time
}

func newWorld() *world {
	w := &world{repo: newMemory(), gw: &gateway{}, acc: &accounts{}, notes: &reminders{}, clock: start}
	w.Billing = NewBilling(w.repo, w.gw, w.acc, w.notes)
	w.now = func() time.Time { return w.clock }
	return w
}

func (w *world) withCard() *world {
	w.repo.methods = []domain.PaymentMethod{{ID: 1, Token: "tok_ok", IsDefault: true}}
	return w
}

func TestSubscribe(t *testing.T) {
	ctx := context.Background()

	t.Run("a paid plan needs a card", func(t *testing.T) {
		_, err := newWorld().Subscribe(ctx, "u", "pro", false)
		require.ErrorIs(t, err, domain.ErrNoPaymentMethod)
	})

	t.Run("charging activates the plan and syncs the tier with a grace period", func(t *testing.T) {
		w := newWorld().withCard()

		s, err := w.Subscribe(ctx, "u", "pro", false)

		require.NoError(t, err)
		assert.Equal(t, domain.StatusActive, s.Status)
		assert.Equal(t, 1, w.gw.charges)
		assert.Equal(t, "pro", w.acc.tier)
		assert.Equal(t, start.Add(30*day).Add(renewalGrace), *w.acc.until)
		assert.True(t, w.repo.subs["u"].Synced)

		_, err = w.Subscribe(ctx, "u", "pro", false)
		require.ErrorIs(t, err, domain.ErrConflict)
		assert.Equal(t, 1, w.gw.charges)
	})

	t.Run("a declined card changes nothing", func(t *testing.T) {
		w := newWorld().withCard()
		w.gw.err = domain.ErrPaymentDeclined

		_, err := w.Subscribe(ctx, "u", "pro", false)

		require.ErrorIs(t, err, domain.ErrPaymentDeclined)
		assert.Empty(t, w.repo.subs)
		assert.Equal(t, domain.TxFailed, w.repo.txs[0].Status)
	})

	t.Run("an unreachable gateway leaves the transaction pending", func(t *testing.T) {
		w := newWorld().withCard()
		w.gw.err = errors.New("timeout")

		_, err := w.Subscribe(ctx, "u", "pro", false)

		require.ErrorIs(t, err, domain.ErrGatewayUnhandled)
		assert.Equal(t, domain.TxPending, w.repo.txs[0].Status)
	})

	t.Run("the trial is free and available once", func(t *testing.T) {
		w := newWorld().withCard()

		s, err := w.Subscribe(ctx, "u", "pro", true)

		require.NoError(t, err)
		assert.Equal(t, domain.StatusTrialing, s.Status)
		assert.Equal(t, start.Add(7*day), s.PeriodEnd)
		assert.Zero(t, w.gw.charges)

		expired := w.repo.subs["u"]
		expire(&expired, start)
		w.repo.subs["u"] = expired
		_, err = w.Subscribe(ctx, "u", "pro", true)
		require.ErrorIs(t, err, domain.ErrConflict)
	})

	t.Run("canceling keeps access, resuming does not charge again", func(t *testing.T) {
		w := newWorld().withCard()
		_, err := w.Subscribe(ctx, "u", "pro", false)
		require.NoError(t, err)

		s, err := w.Subscribe(ctx, "u", "default", false)
		require.NoError(t, err)
		assert.False(t, s.AutoRenew)
		assert.Equal(t, "pro", w.acc.tier)
		assert.Equal(t, start.Add(30*day), *w.acc.until, "no grace without renewal")

		s, err = w.Subscribe(ctx, "u", "pro", false)
		require.NoError(t, err)
		assert.True(t, s.AutoRenew)
		assert.Equal(t, 1, w.gw.charges)
	})

	t.Run("plans that are unknown or withdrawn are refused", func(t *testing.T) {
		w := newWorld()
		_, err := w.Subscribe(ctx, "u", "gold", false)
		require.ErrorIs(t, err, domain.ErrNotFound)
		_, err = w.Subscribe(ctx, "u", "old", false)
		require.ErrorIs(t, err, domain.ErrInvalidInput)
	})
}

func TestRenewal(t *testing.T) {
	ctx := context.Background()
	subscribed := func(t *testing.T) *world {
		t.Helper()
		w := newWorld().withCard()
		_, err := w.Subscribe(ctx, "u", "pro", true)
		require.NoError(t, err)
		return w
	}

	t.Run("reminds once, three days ahead", func(t *testing.T) {
		w := subscribed(t)
		require.NoError(t, w.Tick(ctx))
		assert.Empty(t, w.notes.keys)

		w.clock = start.Add(4 * day)
		require.NoError(t, w.Tick(ctx))
		require.NoError(t, w.Tick(ctx))
		assert.Len(t, w.notes.keys, 1)
	})

	t.Run("the end of the trial is charged", func(t *testing.T) {
		w := subscribed(t)
		w.clock = start.Add(7 * day)

		require.NoError(t, w.Tick(ctx))

		s := w.repo.subs["u"]
		assert.Equal(t, domain.StatusActive, s.Status)
		assert.Equal(t, w.clock.Add(30*day), s.PeriodEnd)
		assert.Equal(t, 1, w.gw.charges)
	})

	t.Run("three declines on separate days expire the subscription", func(t *testing.T) {
		w := subscribed(t)
		w.gw.err = domain.ErrPaymentDeclined
		w.clock = start.Add(7 * day)

		require.NoError(t, w.Tick(ctx))
		assert.Equal(t, domain.StatusPastDue, w.repo.subs["u"].Status)
		require.NoError(t, w.Tick(ctx))
		assert.Equal(t, 1, w.repo.subs["u"].FailedAttempts, "no second attempt on the same day")

		for range 2 {
			w.clock = w.clock.Add(day)
			require.NoError(t, w.Tick(ctx))
		}
		assert.Equal(t, domain.StatusExpired, w.repo.subs["u"].Status)
		assert.Equal(t, "default", w.acc.tier)
		assert.Len(t, w.repo.txs, 3)
		assert.True(t, strings.HasPrefix(w.notes.keys[len(w.notes.keys)-1], "declined:"))
	})

	t.Run("a gateway outage costs no attempt", func(t *testing.T) {
		w := subscribed(t)
		w.gw.err = errors.New("timeout")
		w.clock = start.Add(7 * day)

		require.Error(t, w.Tick(ctx))

		assert.Zero(t, w.repo.subs["u"].FailedAttempts)
		assert.Equal(t, domain.StatusTrialing, w.repo.subs["u"].Status)
	})

	t.Run("without auto renewal the period just ends", func(t *testing.T) {
		w := subscribed(t)
		_, err := w.CancelAutoRenew(ctx, "u")
		require.NoError(t, err)
		w.clock = start.Add(8 * day)

		require.NoError(t, w.Tick(ctx))

		assert.Equal(t, domain.StatusExpired, w.repo.subs["u"].Status)
		assert.Zero(t, w.gw.charges)
		assert.Equal(t, "default", w.acc.tier)
	})

	t.Run("a failed plan sync is retried later", func(t *testing.T) {
		w := newWorld().withCard()
		w.acc.err = errors.New("user service down")
		_, err := w.Subscribe(ctx, "u", "pro", false)
		require.NoError(t, err)
		assert.False(t, w.repo.subs["u"].Synced)

		w.acc.err = nil
		require.NoError(t, w.Tick(ctx))
		assert.True(t, w.repo.subs["u"].Synced)
		assert.Equal(t, "pro", w.acc.tier)
	})
}

func TestRefundAndGrant(t *testing.T) {
	ctx := context.Background()

	t.Run("a refund returns the money once and ends the access", func(t *testing.T) {
		w := newWorld().withCard()
		_, err := w.Subscribe(ctx, "u", "pro", false)
		require.NoError(t, err)

		refund, err := w.Refund(ctx, 1, 0)

		require.NoError(t, err)
		assert.Equal(t, domain.KindRefund, refund.Kind)
		assert.Equal(t, domain.StatusExpired, w.repo.subs["u"].Status)
		assert.Equal(t, "default", w.acc.tier)

		_, err = w.Refund(ctx, 1, 0)
		require.ErrorIs(t, err, domain.ErrConflict)
		_, err = w.Refund(ctx, refund.ID, 0)
		require.ErrorIs(t, err, domain.ErrConflict)
		assert.Equal(t, 1, w.gw.refunds)
	})

	t.Run("parts of a charge are returned until nothing is left", func(t *testing.T) {
		w := newWorld().withCard()
		_, err := w.Subscribe(ctx, "u", "pro", false)
		require.NoError(t, err)

		part, err := w.Refund(ctx, 1, 300)
		require.NoError(t, err)
		assert.EqualValues(t, 300, part.AmountCents)
		assert.Equal(t, domain.StatusActive, w.repo.subs["u"].Status, "a part keeps the access")

		_, err = w.Refund(ctx, 1, 700)
		require.ErrorIs(t, err, domain.ErrInvalidInput, "more than is left")

		rest, err := w.Refund(ctx, 1, 0)
		require.NoError(t, err)
		assert.EqualValues(t, 699, rest.AmountCents)
		assert.Equal(t, domain.StatusExpired, w.repo.subs["u"].Status)

		_, err = w.Refund(ctx, 1, 1)
		require.ErrorIs(t, err, domain.ErrConflict)
		assert.Equal(t, 2, w.gw.refunds)
	})

	t.Run("a refund without an answer is repeated with the same amount, a refused one with any", func(t *testing.T) {
		w := newWorld().withCard()
		_, err := w.Subscribe(ctx, "u", "pro", false)
		require.NoError(t, err)

		w.gw.err = errors.New("timeout")
		_, err = w.Refund(ctx, 1, 300)
		require.ErrorIs(t, err, domain.ErrGatewayUnhandled)
		w.gw.err = nil
		_, err = w.Refund(ctx, 1, 500)
		require.ErrorIs(t, err, domain.ErrConflict)

		w.gw.err = domain.ErrRefundRefused
		_, err = w.Refund(ctx, 1, 300)
		require.ErrorIs(t, err, domain.ErrRefundRefused)
		w.gw.err = nil
		done, err := w.Refund(ctx, 1, 500)
		require.NoError(t, err)
		assert.EqualValues(t, 500, done.AmountCents)
		assert.Equal(t, domain.TxSucceeded, done.Status)
		assert.Len(t, w.repo.txs, 2, "one charge and one refund")
	})

	t.Run("a grant creates temporary access and extends an existing one", func(t *testing.T) {
		w := newWorld()

		s, err := w.GrantPremium(ctx, "u", 5)
		require.NoError(t, err)
		assert.Equal(t, start.Add(5*day), s.PeriodEnd)
		assert.False(t, s.AutoRenew)

		s, err = w.GrantPremium(ctx, "u", 5)
		require.NoError(t, err)
		assert.Equal(t, start.Add(10*day), s.PeriodEnd)

		_, err = w.GrantPremium(ctx, "u", 0)
		require.ErrorIs(t, err, domain.ErrInvalidInput)
	})

	t.Run("a receipt is visible to its owner only", func(t *testing.T) {
		w := newWorld().withCard()
		_, err := w.Subscribe(ctx, "u", "pro", false)
		require.NoError(t, err)

		_, err = w.Receipt(ctx, "u", 1)
		require.NoError(t, err)
		_, err = w.Receipt(ctx, "other", 1)
		require.ErrorIs(t, err, domain.ErrNotFound)
	})
}

func TestValidation(t *testing.T) {
	ctx := context.Background()
	w := newWorld()
	good := domain.Plan{Code: "team", Name: "Team", Tier: "pro", PriceCents: 5, Currency: "USD", PeriodDays: 30}
	require.NoError(t, w.SavePlan(ctx, good))

	for name, mutate := range map[string]func(p *domain.Plan){
		"code":                 func(p *domain.Plan) { p.Code = "A B" },
		"tier":                 func(p *domain.Plan) { p.Tier = "gold" },
		"price":                func(p *domain.Plan) { p.PriceCents = -1 },
		"currency":             func(p *domain.Plan) { p.Currency = "usd" },
		"period":               func(p *domain.Plan) { p.PeriodDays = 0 },
		"default must be free": func(p *domain.Plan) { p.Code = "default" },
	} {
		p := good
		mutate(&p)
		require.ErrorIs(t, w.SavePlan(ctx, p), domain.ErrInvalidInput, name)
	}
	require.ErrorIs(t, w.DeletePlan(ctx, "default"), domain.ErrInvalidInput)

	card := domain.PaymentMethod{Token: "tok_1", Brand: "visa", Last4: "4242", ExpMonth: 5, ExpYear: 2026}
	_, err := w.AddMethod(ctx, card)
	require.NoError(t, err)
	for name, mutate := range map[string]func(m *domain.PaymentMethod){
		"a raw card number": func(m *domain.PaymentMethod) { m.Token = "4242424242424242" },
		"last4":             func(m *domain.PaymentMethod) { m.Last4 = "42" },
		"expired":           func(m *domain.PaymentMethod) { m.ExpMonth = 4 },
		"month":             func(m *domain.PaymentMethod) { m.ExpMonth = 13 },
	} {
		m := card
		mutate(&m)
		_, err = w.AddMethod(ctx, m)
		require.ErrorIs(t, err, domain.ErrInvalidInput, name)
	}
}
