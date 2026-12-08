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

	"github.com/ReilEgor/Vaca/services/PaymentService/internal/domain"
)

type fake struct {
	domain.Billing

	err error
}

func (f fake) Plans(context.Context, bool) ([]domain.Plan, error)    { return []domain.Plan{}, f.err }
func (f fake) SavePlan(context.Context, domain.Plan) error           { return f.err }
func (f fake) DeletePlan(context.Context, string) error              { return f.err }
func (f fake) SetDefaultMethod(context.Context, string, int64) error { return f.err }
func (f fake) DeleteMethod(context.Context, string, int64) error     { return f.err }
func (f fake) Stats(context.Context) (domain.Stats, error)           { return domain.Stats{}, f.err }

func (f fake) Methods(context.Context, string) ([]domain.PaymentMethod, error) {
	return []domain.PaymentMethod{}, f.err
}

func (f fake) AddMethod(context.Context, domain.PaymentMethod) (*domain.PaymentMethod, error) {
	return &domain.PaymentMethod{Token: "tok_secret"}, f.err
}

func (f fake) Subscription(context.Context, string) (*domain.Subscription, error) {
	return &domain.Subscription{}, f.err
}

func (f fake) Subscribe(context.Context, string, string, bool) (*domain.Subscription, error) {
	return &domain.Subscription{}, f.err
}

func (f fake) CancelAutoRenew(context.Context, string) (*domain.Subscription, error) {
	return &domain.Subscription{}, f.err
}

func (f fake) Transactions(context.Context, string, int, int) ([]domain.Transaction, int64, error) {
	return []domain.Transaction{}, 0, f.err
}

func (f fake) Receipt(context.Context, string, int64) (*domain.Transaction, error) {
	return &domain.Transaction{ID: 3, AmountCents: 999, Currency: "USD"}, f.err
}

func (f fake) GrantPremium(context.Context, string, int) (*domain.Subscription, error) {
	return &domain.Subscription{}, f.err
}

func (f fake) EditMethod(context.Context, string, int64, domain.MethodEdit) (*domain.PaymentMethod, error) {
	return &domain.PaymentMethod{}, f.err
}

func (f fake) Refund(context.Context, int64, int64) (*domain.Transaction, error) {
	return &domain.Transaction{}, f.err
}

func (f fake) Provider(context.Context) (string, error) { return domain.ProviderSandbox, f.err }

func (f fake) StartCheckout(context.Context, string, string, bool) (*domain.CheckoutForm, error) {
	return &domain.CheckoutForm{}, f.err
}

func (f fake) ConfirmCheckout(context.Context, string, string) (*domain.Checkout, error) {
	return &domain.Checkout{UserID: "u1"}, f.err
}

func (f fake) Callback(context.Context, string, string) error { return f.err }

// The callback has no user token: the signature checked by the use case authenticates it.
func TestCallback(t *testing.T) {
	post := func(uc fake, body string) int {
		gin.SetMode(gin.TestMode)
		req := httptest.NewRequestWithContext(context.Background(), http.MethodPost,
			"/api/v1/billing/liqpay/callback", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		rec := httptest.NewRecorder()
		NewServer(uc, mocks.NewVerifier(t)).Handler().ServeHTTP(rec, req)
		return rec.Code
	}

	assert.Equal(t, http.StatusNoContent, post(fake{}, "data=d&signature=s"))
	assert.Equal(t, http.StatusBadRequest, post(fake{}, "data=d"))
	assert.Equal(t, http.StatusBadRequest, post(fake{err: domain.ErrInvalidInput}, "data=d&signature=bad"))
	assert.Equal(t, http.StatusBadRequest, post(fake{}, "data="+strings.Repeat("a", maxCallback)+"&signature=s"))
}

func serve(t *testing.T, uc fake, role authkit.Role, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	gin.SetMode(gin.TestMode)
	v := mocks.NewVerifier(t)
	v.On("Verify", mock.Anything, "tok").Return(authkit.Claims{Subject: "u1", Role: role}, nil).Maybe()
	req := httptest.NewRequestWithContext(context.Background(), method, path, strings.NewReader(body))
	if role != "" {
		req.Header.Set("Authorization", "Bearer tok")
	}
	rec := httptest.NewRecorder()
	NewServer(uc, v).Handler().ServeHTTP(rec, req)
	return rec
}

const base = "/api/v1/billing"

var routes = []struct {
	method, path, body string
	min                authkit.Role
	status             int
}{
	{http.MethodGet, "/subscription", "", authkit.RoleUser, 200},
	{http.MethodGet, "/provider", "", authkit.RoleUser, 200},
	{http.MethodPost, "/checkout", `{"plan":"pro"}`, authkit.RoleUser, 201},
	{http.MethodPost, "/checkout/vaca-1/confirm", "", authkit.RoleUser, 200},
	{http.MethodPost, "/subscription", `{"plan":"pro"}`, authkit.RoleUser, 200},
	{http.MethodDelete, "/subscription", "", authkit.RoleUser, 200},
	{http.MethodGet, "/payment-methods", "", authkit.RoleUser, 200},
	{http.MethodPost, "/payment-methods", `{}`, authkit.RoleUser, 201},
	{http.MethodPut, "/payment-methods/1/default", "", authkit.RoleUser, 204},
	{http.MethodDelete, "/payment-methods/1", "", authkit.RoleUser, 204},
	{http.MethodGet, "/transactions", "", authkit.RoleUser, 200},
	{http.MethodGet, "/transactions/3/receipt", "", authkit.RoleUser, 200},
	{http.MethodGet, "/manage/users/u2/subscription", "", authkit.RoleManager, 200},
	{http.MethodGet, "/manage/users/u2/transactions", "", authkit.RoleManager, 200},
	{http.MethodPost, "/manage/users/u2/grant", `{"days":3}`, authkit.RoleManager, 200},
	{http.MethodPost, "/manage/transactions/3/refund", "", authkit.RoleManager, 200},
	{http.MethodPost, "/manage/transactions/3/refund", `{"amount_cents":300}`, authkit.RoleManager, 200},
	{http.MethodPatch, "/payment-methods/1", `{"label":"Work card"}`, authkit.RoleUser, 200},
	{http.MethodGet, "/admin/plans", "", authkit.RoleAdmin, 200},
	{http.MethodPut, "/admin/plans/team", `{"name":"x"}`, authkit.RoleAdmin, 204},
	{http.MethodDelete, "/admin/plans/team", "", authkit.RoleAdmin, 204},
	{http.MethodGet, "/admin/stats", "", authkit.RoleAdmin, 200},
}

func TestAccessAndStatuses(t *testing.T) {
	for _, r := range routes {
		assert.Equal(t, http.StatusUnauthorized, serve(t, fake{}, "", r.method, base+r.path, r.body).Code, r.path)
		assert.Equal(t, r.status, serve(t, fake{}, r.min, r.method, base+r.path, r.body).Code, r.path)
		if r.min != authkit.RoleUser {
			below := authkit.RoleUser
			if r.min == authkit.RoleAdmin {
				below = authkit.RoleManager
			}
			assert.Equal(t, http.StatusForbidden, serve(t, fake{}, below, r.method, base+r.path, r.body).Code, r.path)
		}
		rec := serve(t, fake{err: errors.New("pq: boom")}, r.min, r.method, base+r.path, r.body)
		assert.Equal(t, http.StatusInternalServerError, rec.Code, r.path)
		assert.NotContains(t, rec.Body.String(), "pq:")
	}
	assert.Equal(t, http.StatusOK, serve(t, fake{}, "", http.MethodGet, base+"/plans", "").Code, "plans are public")
}

func TestDomainErrorsAndOutput(t *testing.T) {
	for _, m := range statuses {
		rec := serve(t, fake{err: m.err}, authkit.RoleUser, http.MethodPost, base+"/subscription", `{}`)
		assert.Equal(t, m.status, rec.Code, m.err.Error())
	}
	for _, path := range []string{"/payment-methods/x", "/transactions/x/receipt"} {
		method := http.MethodGet
		if strings.HasPrefix(path, "/payment") {
			method = http.MethodDelete
		}
		assert.Equal(t, http.StatusBadRequest, serve(t, fake{}, authkit.RoleUser, method, base+path, "").Code)
	}
	zero := serve(t, fake{}, authkit.RoleManager, http.MethodPost, base+"/manage/transactions/3/refund",
		`{"amount_cents":0}`)
	assert.Equal(t, http.StatusBadRequest, zero.Code, "an amount of zero is not everything")
	bad := serve(t, fake{}, authkit.RoleUser, http.MethodPost, base+"/subscription", "[")
	assert.Equal(t, http.StatusBadRequest, bad.Code)

	receipt := serve(t, fake{}, authkit.RoleUser, http.MethodGet, base+"/transactions/3/receipt", "")
	assert.Contains(t, receipt.Header().Get("Content-Disposition"), "receipt-3.txt")
	assert.Contains(t, receipt.Body.String(), "9.99 USD")

	added := serve(t, fake{}, authkit.RoleUser, http.MethodPost, base+"/payment-methods", `{}`)
	assert.NotContains(t, added.Body.String(), "tok_secret", "the gateway token is never returned")
}
