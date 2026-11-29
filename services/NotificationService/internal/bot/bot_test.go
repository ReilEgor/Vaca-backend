package bot

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ReilEgor/Vaca/services/NotificationService/internal/domain"
)

type fake struct {
	linkErr error
	codes   []string
	replies []string
}

func (f *fake) LinkTelegram(_ context.Context, code string, _ int64) error {
	f.codes = append(f.codes, code)
	return f.linkErr
}

func (f *fake) Send(_ context.Context, _ int64, text string) error {
	f.replies = append(f.replies, text)
	return nil
}

func message(text, chatType string) Update {
	var u Update
	u.Message.Text, u.Message.Chat.ID, u.Message.Chat.Type = text, 5, chatType
	return u
}

func TestHandle(t *testing.T) {
	ctx := context.Background()
	f := &fake{}

	require.NoError(t, Handle(ctx, f, f, message("/start ABC", "private")))
	require.NoError(t, Handle(ctx, f, f, message("/start", "private")))
	require.NoError(t, Handle(ctx, f, f, message("/start ABC", "group")))
	assert.Equal(t, []string{"ABC"}, f.codes, "no code and a group chat link nothing")
	require.Len(t, f.replies, 2)
	assert.Contains(t, f.replies[0], "Done!")

	f.linkErr = domain.ErrInvalidInput
	require.NoError(t, Handle(ctx, f, f, message("XYZ", "private")))
	assert.Contains(t, f.replies[2], "invalid or expired")

	f.linkErr = errors.New("user service is down")
	require.Error(t, Handle(ctx, f, f, message("XYZ", "private")))
}

func TestPoller(t *testing.T) {
	var offsets []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/botsecret/getUpdates", r.URL.Path)
		offsets = append(offsets, r.URL.Query().Get("offset"))
		_, err := w.Write([]byte(`{"ok":true,"result":[{"update_id":7,"message":{"text":"a"}},` +
			`{"update_id":8,"message":{"text":"b"}}]}`))
		assert.NoError(t, err)
	}))
	t.Cleanup(server.Close)
	var handled []string
	failB := true
	p := NewPoller(server.URL, func(context.Context) (string, error) { return "secret", nil },
		func(_ context.Context, u Update) error {
			if u.Message.Text == "b" && failB {
				return errors.New("later")
			}
			handled = append(handled, u.Message.Text)
			return nil
		})
	ctx := context.Background()

	require.Error(t, p.once(ctx))
	failB = false
	require.NoError(t, p.once(ctx))
	require.NoError(t, p.once(ctx))

	assert.Equal(t, []string{"0", "8", "9"}, offsets, "a failed update is asked for again")
	assert.Equal(t, []string{"a", "a", "b", "a", "b"}, handled)
}

func TestPollerProblemsKeepTheTokenSecret(t *testing.T) {
	token := func(value string) func(context.Context) (string, error) {
		return func(context.Context) (string, error) { return value, nil }
	}
	require.ErrorIs(t, NewPoller("http://x", token(""), nil).once(context.Background()), errNoToken)

	err := NewPoller("http://127.0.0.1:1", token("123:topsecret"), nil).once(context.Background())
	require.Error(t, err)
	assert.NotContains(t, err.Error(), "topsecret")

	refused := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusConflict)
	}))
	t.Cleanup(refused.Close)
	p := NewPoller(refused.URL, token("t"), nil)
	require.ErrorContains(t, p.once(context.Background()), "409")

	p.pause = time.Millisecond
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	p.Run(ctx) // returns when the context ends
}
