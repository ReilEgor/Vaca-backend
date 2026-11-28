package clients

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ReilEgor/Vaca/services/PaymentService/internal/domain"
)

func TestSandboxGateway(t *testing.T) {
	ctx := context.Background()
	g := SandboxGateway{}

	a, err := g.Charge(ctx, "tok_ok", 1, "USD", "k")
	require.NoError(t, err)
	b, err := g.Charge(ctx, "tok_ok", 1, "USD", "k")
	require.NoError(t, err)
	assert.Equal(t, a, b, "the same key gives the same charge")
	_, err = g.Charge(ctx, "tok_decline", 1, "USD", "k")
	require.ErrorIs(t, err, domain.ErrPaymentDeclined)
	_, err = g.Refund(ctx, a, 1, "r")
	require.NoError(t, err)
}

func TestInternalClients(t *testing.T) {
	ctx := context.Background()
	var path, body string
	status := http.StatusNoContent
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path = r.URL.Path
		b, err := io.ReadAll(r.Body)
		assert.NoError(t, err)
		body = string(b)
		w.WriteHeader(status)
	}))
	t.Cleanup(s.Close)

	require.NoError(t, NewAccounts(s.URL, "t").SetPlan(ctx, "u1", "pro", nil))
	assert.Equal(t, "/internal/users/u1/plan", path)
	assert.JSONEq(t, `{"plan":"pro","expires_at":null}`, body)

	status = http.StatusAccepted
	require.NoError(t, NewReminders(s.URL, "t").Notify(ctx, "u1", "k", "T", "B"))
	assert.Equal(t, "/internal/notify", path)
	require.Error(t, NewAccounts(s.URL, "t").SetPlan(ctx, "u1", "pro", nil))

	status = http.StatusInternalServerError
	require.Error(t, NewReminders(s.URL, "t").Notify(ctx, "u1", "k", "T", "B"))
	require.Error(t, NewReminders("http://127.0.0.1:1", "t").Notify(ctx, "u1", "k", "T", "B"))
}
