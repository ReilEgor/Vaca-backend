package gateway

import (
	"context"
	"testing"

	"github.com/ReilEgor/Vaca/dbkit"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ReilEgor/Vaca/services/PaymentService/internal/domain"
)

type memory struct{ stored Stored }

func (m *memory) GatewaySettings(context.Context) (Stored, error) { return m.stored, nil }

func (m *memory) SaveGatewaySettings(_ context.Context, s Stored) error {
	m.stored = s
	return nil
}

type charger struct{ charged int }

func (c *charger) Charge(context.Context, string, int64, string, string) (string, error) {
	c.charged++
	return "ref", nil
}

func (c *charger) Refund(context.Context, string, int64, string) (string, error) { return "back", nil }

func TestSettingsAndGuard(t *testing.T) {
	ctx := context.Background()
	secrets, err := dbkit.NewSecrets("k")
	require.NoError(t, err)
	repo := &memory{stored: Stored{Provider: Sandbox, Enabled: true}}
	manager := NewManager(repo, secrets)

	require.NoError(t, manager.Save(ctx, Settings{Provider: Sandbox, MerchantID: " shop ", SecretKey: "sk_live"}))
	got, err := manager.Get(ctx)
	require.NoError(t, err)
	assert.Equal(t, Settings{Provider: Sandbox, MerchantID: "shop", SecretSet: true}, got)
	assert.NotContains(t, string(repo.stored.Secret), "sk_live")

	sealed := repo.stored.Secret
	require.NoError(t, manager.Save(ctx, Settings{Provider: Sandbox, Enabled: false}))
	assert.Equal(t, sealed, repo.stored.Secret, "an empty secret keeps the stored one")

	require.ErrorIs(t, manager.Save(ctx, Settings{Provider: "stripe"}), domain.ErrInvalidInput)
	repo.stored.MerchantID, repo.stored.Secret = "", nil
	require.ErrorIs(t, manager.Save(ctx, Settings{Provider: LiqPay, MerchantID: "sandbox_pub"}), domain.ErrInvalidInput)
	_, _, err = manager.Credentials(ctx)
	require.Error(t, err)
	require.NoError(t, manager.Save(ctx, Settings{Provider: LiqPay, MerchantID: "sandbox_pub", SecretKey: "priv"}))
	public, private, err := manager.Credentials(ctx)
	require.NoError(t, err)
	assert.Equal(t, []string{"sandbox_pub", "priv"}, []string{public, private})
	selected, _, err := manager.Mode(ctx)
	require.NoError(t, err)
	assert.True(t, selected)

	own, other := &charger{}, &charger{}
	router := Router{Sandbox: own, LiqPay: other}
	_, err = router.Charge(ctx, "tok_x", 1, "USD", "k")
	require.NoError(t, err)
	_, err = router.Charge(ctx, "tok_lp_ip|card", 1, "USD", "k")
	require.NoError(t, err)
	assert.Equal(t, []int{1, 1}, []int{own.charged, other.charged})
	_, err = router.Refund(ctx, "lp_order", 1, "k")
	require.NoError(t, err)

	noKey, err := dbkit.NewSecrets("")
	require.NoError(t, err)
	err = NewManager(repo, noKey).Save(ctx, Settings{Provider: Sandbox, SecretKey: "x"})
	require.ErrorIs(t, err, domain.ErrInvalidInput)

	inner := &charger{}
	guard := Guard{Gateway: inner, Settings: manager}
	_, err = guard.Charge(ctx, "t", 100, "USD", "key")
	require.ErrorIs(t, err, ErrDisabled)
	assert.Zero(t, inner.charged)
	ref, err := guard.Refund(ctx, "r", 100, "key")
	require.NoError(t, err)
	assert.Equal(t, "back", ref, "refunds work while the payments are off")

	require.NoError(t, manager.Save(ctx, Settings{Provider: Sandbox, Enabled: true}))
	ref, err = guard.Charge(ctx, "t", 100, "USD", "key")
	require.NoError(t, err)
	assert.Equal(t, "ref", ref)
}
