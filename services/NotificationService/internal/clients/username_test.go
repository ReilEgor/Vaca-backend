package clients

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTelegramUsername(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/botgood/getMe" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if _, err := w.Write([]byte(`{"ok":true,"result":{"username":"vaca_bot"}}`)); err != nil {
			t.Error(err)
		}
	}))
	defer server.Close()

	name, err := NewTelegram(server.URL, "good").Username(context.Background())
	require.NoError(t, err)
	assert.Equal(t, "vaca_bot", name)

	_, err = NewTelegram(server.URL, "bad").Username(context.Background())
	require.Error(t, err)
	assert.NotContains(t, err.Error(), "bad", "the token must not reach the log")
}
