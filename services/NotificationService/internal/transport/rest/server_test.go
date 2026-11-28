package rest

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ReilEgor/Vaca/authkit"
	"github.com/ReilEgor/Vaca/authkit/mocks"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"

	"github.com/ReilEgor/Vaca/services/NotificationService/internal/domain"
)

type fakeNotifier struct {
	domain.Notifier

	err         error
	historyUser string
}

func (f *fakeNotifier) History(_ context.Context, user string, _, _ int) ([]domain.Notification, int64, error) {
	f.historyUser = user
	return []domain.Notification{}, 0, f.err
}

func (f *fakeNotifier) Log(context.Context, domain.LogFilter) ([]domain.Notification, int64, error) {
	return []domain.Notification{}, 0, f.err
}
func (f *fakeNotifier) Stats(context.Context) (domain.Stats, error) { return domain.Stats{}, f.err }
func (f *fakeNotifier) Resend(context.Context, int64) error         { return f.err }
func (f *fakeNotifier) Broadcast(context.Context, string, string, string) (int, error) {
	return 2, f.err
}

func (f *fakeNotifier) GetTemplate(context.Context, string) (*domain.Template, error) {
	return &domain.Template{}, f.err
}

func (f *fakeNotifier) SaveTemplate(context.Context, string, string) (*domain.Template, error) {
	return &domain.Template{}, f.err
}

func (f *fakeNotifier) Notify(context.Context, string, domain.Type, string, string, string) error {
	return f.err
}

type fakeBot struct {
	err  error
	code string
}

func (b *fakeBot) LinkTelegram(_ context.Context, code string, _ int64) error {
	b.code = code
	return b.err
}

type fakeSender struct{ texts []string }

func (s *fakeSender) Send(_ context.Context, _ int64, text string) error {
	s.texts = append(s.texts, text)
	return nil
}

func serve(s *Server, method, path, body string, headers map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequestWithContext(context.Background(), method, path, strings.NewReader(body))
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	return rec
}

func server(t *testing.T, role authkit.Role, uc *fakeNotifier, bot *fakeBot, sender *fakeSender) *Server {
	t.Helper()
	gin.SetMode(gin.TestMode)
	v := mocks.NewVerifier(t)
	v.On("Verify", mock.Anything, "tok").Return(authkit.Claims{Subject: "u1", Role: role}, nil).Maybe()
	return NewServer(uc, v, bot, sender, Config{InternalToken: "in", WebhookSecret: "hook"})
}

var bearer = map[string]string{"Authorization": "Bearer tok"}

func TestRoutes(t *testing.T) {
	const base = "/api/v1/notifications"
	routes := []struct {
		method, path, body string
		want               int
	}{
		{http.MethodGet, base + "/admin/log?status=failed", "", http.StatusOK},
		{http.MethodGet, base + "/admin/stats", "", http.StatusOK},
		{http.MethodPost, base + "/admin/5/resend", "", http.StatusAccepted},
		{http.MethodPost, base + "/admin/broadcast", `{"title":"t","body":"b"}`, http.StatusAccepted},
		{http.MethodGet, base + "/admin/templates/message", "", http.StatusOK},
		{http.MethodPut, base + "/admin/templates/message", `{"body":"x"}`, http.StatusOK},
	}

	t.Run("history is limited to the caller", func(t *testing.T) {
		uc := &fakeNotifier{}
		s := server(t, authkit.RoleUser, uc, &fakeBot{}, &fakeSender{})

		rec := serve(s, http.MethodGet, base, "", bearer)

		assert.Equal(t, http.StatusOK, rec.Code)
		assert.Equal(t, "u1", uc.historyUser)
		assert.Equal(t, http.StatusUnauthorized, serve(s, http.MethodGet, base, "", nil).Code)
	})

	t.Run("a user cannot reach the admin area", func(t *testing.T) {
		s := server(t, authkit.RoleUser, &fakeNotifier{}, &fakeBot{}, &fakeSender{})
		for _, r := range routes {
			assert.Equal(t, http.StatusForbidden, serve(s, r.method, r.path, r.body, bearer).Code, r.path)
		}
	})

	t.Run("a manager can, and errors are mapped", func(t *testing.T) {
		for err, status := range map[error]int{
			nil:                    0,
			domain.ErrNotFound:     http.StatusNotFound,
			domain.ErrInvalidInput: http.StatusBadRequest,
			errors.New("pq: boom"): http.StatusInternalServerError,
		} {
			s := server(t, authkit.RoleManager, &fakeNotifier{err: err}, &fakeBot{}, &fakeSender{})
			for _, r := range routes {
				want := status
				if want == 0 {
					want = r.want
				}
				rec := serve(s, r.method, r.path, r.body, bearer)
				assert.Equal(t, want, rec.Code, r.path)
				assert.NotContains(t, rec.Body.String(), "pq:")
			}
		}
	})

	t.Run("bad input", func(t *testing.T) {
		s := server(t, authkit.RoleAdmin, &fakeNotifier{}, &fakeBot{}, &fakeSender{})
		assert.Equal(t, http.StatusBadRequest, serve(s, http.MethodPost, base+"/admin/x/resend", "", bearer).Code)
		assert.Equal(t, http.StatusBadRequest, serve(s, http.MethodPost, base+"/admin/broadcast", "[", bearer).Code)
		assert.Equal(t, http.StatusBadRequest,
			serve(s, http.MethodPut, base+"/admin/templates/message", "[", bearer).Code)
	})

	t.Run("internal notify needs the secret", func(t *testing.T) {
		s := server(t, authkit.RoleUser, &fakeNotifier{}, &fakeBot{}, &fakeSender{})
		body := `{"user_id":"u","type":"billing","dedup_key":"k","title":"t"}`

		assert.Equal(t, http.StatusUnauthorized, serve(s, http.MethodPost, "/internal/notify", body, nil).Code)
		ok := map[string]string{"X-Internal-Token": "in"}
		assert.Equal(t, http.StatusAccepted, serve(s, http.MethodPost, "/internal/notify", body, ok).Code)
		assert.Equal(t, http.StatusBadRequest, serve(s, http.MethodPost, "/internal/notify", "[", ok).Code)
	})
}

func TestWebhook(t *testing.T) {
	secret := map[string]string{"X-Telegram-Bot-Api-Secret-Token": "hook"}
	message := `{"message":{"text":"/start ABCD","chat":{"id":4,"type":"private"}}}`

	tests := []struct {
		name  string
		body  string
		err   error
		want  int
		reply string
		code  string
	}{
		{"valid code", message, nil, http.StatusOK, "Done", "ABCD"},
		{"bad code", message, domain.ErrInvalidInput, http.StatusOK, "invalid or expired", "ABCD"},
		{"user service down", message, errors.New("down"), http.StatusInternalServerError, "", "ABCD"},
		{
			"bare start", `{"message":{"text":"/start","chat":{"id":4,"type":"private"}}}`, nil,
			http.StatusOK, "Send the code", "",
		},
		{
			"group chats are ignored", `{"message":{"text":"A","chat":{"id":4,"type":"group"}}}`, nil,
			http.StatusOK, "", "",
		},
		{"garbage", `[`, nil, http.StatusBadRequest, "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			bot, sender := &fakeBot{err: tt.err}, &fakeSender{}
			s := server(t, authkit.RoleUser, &fakeNotifier{}, bot, sender)

			rec := serve(s, http.MethodPost, "/telegram/webhook", tt.body, secret)

			assert.Equal(t, tt.want, rec.Code)
			assert.Equal(t, tt.code, bot.code)
			if tt.reply == "" {
				assert.Empty(t, sender.texts)
				return
			}
			assert.Contains(t, strings.Join(sender.texts, ""), tt.reply)
		})
	}

	s := server(t, authkit.RoleUser, &fakeNotifier{}, &fakeBot{}, &fakeSender{})
	assert.Equal(t, http.StatusUnauthorized, serve(s, http.MethodPost, "/telegram/webhook", message, nil).Code)
}
