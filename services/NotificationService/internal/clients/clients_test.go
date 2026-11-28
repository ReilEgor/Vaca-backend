package clients

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ReilEgor/Vaca/services/NotificationService/internal/domain"
)

func server(t *testing.T, status int, body string, seen *http.Request, sent *string) *httptest.Server {
	t.Helper()
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if seen != nil {
			*seen = *r
		}
		if sent != nil {
			b, err := io.ReadAll(r.Body)
			assert.NoError(t, err)
			*sent = string(b)
		}
		w.WriteHeader(status)
		_, err := w.Write([]byte(body))
		assert.NoError(t, err)
	}))
	t.Cleanup(s.Close)
	return s
}

func TestTelegramSend(t *testing.T) {
	ctx := context.Background()

	t.Run("success", func(t *testing.T) {
		var req http.Request
		var body string
		s := server(t, http.StatusOK, "{}", &req, &body)

		require.NoError(t, NewTelegram(s.URL, "T").Send(ctx, 5, "hi"))
		assert.Equal(t, "/botT/sendMessage", req.URL.Path)
		assert.JSONEq(t, `{"chat_id":5,"text":"hi","disable_web_page_preview":true}`, body)
	})

	for status, permanent := range map[int]bool{
		http.StatusForbidden: true, http.StatusBadRequest: true,
		http.StatusTooManyRequests: false, http.StatusBadGateway: false,
	} {
		s := server(t, status, "", nil, nil)

		err := NewTelegram(s.URL, "T").Send(ctx, 5, "hi")

		require.Error(t, err)
		assert.Equal(t, permanent, errors.Is(err, domain.ErrPermanent), status)
	}

	t.Run("a network error does not leak the token", func(t *testing.T) {
		err := NewTelegram("http://127.0.0.1:1", "SECRET").Send(ctx, 5, "hi")

		require.Error(t, err)
		assert.NotContains(t, err.Error(), "SECRET")
	})

	require.NoError(t, LogSender{}.Send(ctx, 1, "x"))
}

func TestUserService(t *testing.T) {
	ctx := context.Background()

	t.Run("recipients", func(t *testing.T) {
		var req http.Request
		s := server(t, http.StatusOK, `{"items":[{"user_id":"u","chat_id":3,
			"settings":{"frequency":"daily","types":["billing"]},"subscriptions":[{"keyword":"go"}]}]}`, &req, nil)

		got, err := NewUserService(s.URL, "sec").Recipients(ctx)

		require.NoError(t, err)
		require.Len(t, got, 1)
		assert.Equal(t, "go", got[0].Subscriptions[0].Keyword)
		assert.Equal(t, "sec", req.Header.Get("X-Internal-Token"))
	})

	t.Run("recipients failure", func(t *testing.T) {
		s := server(t, http.StatusUnauthorized, "", nil, nil)

		_, err := NewUserService(s.URL, "x").Recipients(ctx)

		require.Error(t, err)
	})

	t.Run("link", func(t *testing.T) {
		var body string
		ok := server(t, http.StatusNoContent, "", nil, &body)
		require.NoError(t, NewUserService(ok.URL, "s").LinkTelegram(ctx, "AB", 9))
		assert.JSONEq(t, `{"code":"AB","chat_id":9}`, body)

		bad := server(t, http.StatusBadRequest, "", nil, nil)
		require.ErrorIs(t, NewUserService(bad.URL, "s").LinkTelegram(ctx, "AB", 9), domain.ErrInvalidInput)

		down := server(t, http.StatusInternalServerError, "", nil, nil)
		require.Error(t, NewUserService(down.URL, "s").LinkTelegram(ctx, "AB", 9))
	})
}
