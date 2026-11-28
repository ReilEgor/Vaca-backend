package dbkit

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSecrets(t *testing.T) {
	secrets, err := NewSecrets("passphrase")
	require.NoError(t, err)

	first, err := secrets.Seal("bot-token")
	require.NoError(t, err)
	second, err := secrets.Seal("bot-token")
	require.NoError(t, err)
	assert.NotContains(t, string(first), "bot-token")
	assert.NotEqual(t, first, second, "every value gets its own nonce")

	got, err := secrets.Open(first)
	require.NoError(t, err)
	assert.Equal(t, "bot-token", got)

	other, err := NewSecrets("another")
	require.NoError(t, err)
	_, err = other.Open(first)
	require.Error(t, err)
	_, err = secrets.Open([]byte("x"))
	require.Error(t, err)

	none, err := NewSecrets("")
	require.NoError(t, err)
	_, err = none.Seal("x")
	require.ErrorIs(t, err, ErrNoSecretKey)
	_, err = none.Open(first)
	require.ErrorIs(t, err, ErrNoSecretKey)
}
