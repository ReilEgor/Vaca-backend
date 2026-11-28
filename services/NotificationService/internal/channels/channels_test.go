package channels

import (
	"context"
	"testing"

	"github.com/ReilEgor/Vaca/dbkit"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ReilEgor/Vaca/services/NotificationService/internal/domain"
)

const botToken = "123456:abcdefghijklmnopqrstuvwxyz"

type memory struct{ stored Stored }

func (m *memory) ChannelSettings(context.Context) (Stored, error) { return m.stored, nil }

func (m *memory) SaveChannelSettings(_ context.Context, s Stored) error {
	m.stored = s
	return nil
}

type sender struct{ sent *[]string }

func (s sender) Send(_ context.Context, _ int64, text string) error {
	*s.sent = append(*s.sent, text)
	return nil
}

func TestManager(t *testing.T) {
	ctx := context.Background()
	secrets, err := dbkit.NewSecrets("k")
	require.NoError(t, err)
	repo := &memory{stored: Stored{TelegramEnabled: true}}
	var offline, online []string
	var used string
	manager := NewManager(repo, secrets, "", func(token string) domain.Sender {
		used = token
		return sender{&online}
	}, sender{&offline})

	require.NoError(t, manager.Send(ctx, 1, "logged"))
	assert.Equal(t, []string{"logged"}, offline, "without a token the message is only logged")

	require.NoError(t, manager.Save(ctx, Settings{TelegramEnabled: true, TelegramToken: botToken}))
	assert.NotContains(t, string(repo.stored.Token), botToken)
	require.NoError(t, manager.Send(ctx, 1, "real"))
	assert.Equal(t, botToken, used)
	got, err := manager.Get(ctx)
	require.NoError(t, err)
	assert.Equal(t, Settings{TelegramEnabled: true, TokenSource: "settings"}, got)

	perHour, attempts := manager.Limits(ctx, 10, 5)
	assert.Equal(t, []int{10, 5}, []int{perHour, attempts})
	require.NoError(t, manager.Save(ctx, Settings{PerUserHourlyLimit: 3, MaxAttempts: 2}))
	perHour, attempts = manager.Limits(ctx, 10, 5)
	assert.Equal(t, []int{3, 2}, []int{perHour, attempts})
	require.ErrorIs(t, manager.Send(ctx, 1, "later"), domain.ErrChannelDisabled)

	for _, bad := range []Settings{{TelegramToken: "nope"}, {PerUserHourlyLimit: -1}, {MaxAttempts: maxAttempts + 1}} {
		require.ErrorIs(t, manager.Save(ctx, bad), domain.ErrInvalidInput)
	}
}
