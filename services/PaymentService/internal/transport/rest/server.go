// Package rest is the HTTP transport of the PaymentService.
package rest

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/ReilEgor/Vaca/authkit"
	"github.com/ReilEgor/Vaca/authkit/ginauth"
	"github.com/gin-gonic/gin"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	"github.com/ReilEgor/Vaca/services/PaymentService/internal/domain"
)

const (
	readHeaderTimeout = 5 * time.Second
	shutdownTimeout   = 10 * time.Second
	centsPerUnit      = 100
)

// Server serves the billing API.
type Server struct {
	engine *gin.Engine
	uc     domain.Billing
}

// NewServer wires the routes.
func NewServer(uc domain.Billing, verifier authkit.Verifier, opts ...Option) *Server {
	var o options
	for _, apply := range opts {
		apply(&o)
	}
	s := &Server{engine: gin.New(), uc: uc}
	s.engine.Use(gin.Recovery(), ginauth.Audit(o.audit))
	s.engine.GET("/metrics", gin.WrapH(promhttp.Handler()))
	s.engine.GET("/health", func(c *gin.Context) { c.JSON(http.StatusOK, gin.H{"status": "ok"}) })

	api := s.engine.Group("/api/v1/billing")
	api.GET("/plans", s.plans) // public: guests compare plans
	api.POST("/liqpay/callback", s.callback)

	me := api.Group("", ginauth.Authenticate(verifier))
	me.GET("/subscription", s.subscription)
	me.POST("/subscription", s.subscribe)
	me.DELETE("/subscription", s.cancel)
	me.GET("/payment-methods", s.methods)
	me.POST("/payment-methods", s.addMethod)
	me.PUT("/payment-methods/:id/default", s.setDefaultMethod)
	me.PATCH("/payment-methods/:id", s.editMethod)
	me.DELETE("/payment-methods/:id", s.deleteMethod)
	me.GET("/provider", s.provider)
	me.POST("/checkout", s.startCheckout)
	me.POST("/checkout/:order/confirm", s.confirmCheckout)
	me.GET("/transactions", s.transactions)
	me.GET("/transactions/:id/receipt", s.receipt)

	manager := me.Group("/manage", ginauth.RequireRole(authkit.RoleManager))
	manager.GET("/users/:user/subscription", s.userSubscription)
	manager.GET("/users/:user/transactions", s.userTransactions)
	manager.POST("/users/:user/grant", s.grant)
	manager.POST("/transactions/:id/refund", s.refund)

	admin := me.Group("/admin", ginauth.RequireRole(authkit.RoleAdmin))
	admin.GET("/plans", s.allPlans)
	admin.PUT("/plans/:code", s.savePlan)
	admin.DELETE("/plans/:code", s.deletePlan)
	admin.GET("/stats", s.stats)
	gatewayRoutes(admin, o.gateway)
	return s
}

// Handler exposes the router, mainly for tests.
func (s *Server) Handler() http.Handler { return s.engine }

// Run serves HTTP until the context is canceled, then shuts down gracefully.
func (s *Server) Run(ctx context.Context, port string) error {
	srv := &http.Server{Addr: ":" + port, Handler: s.engine, ReadHeaderTimeout: readHeaderTimeout}
	errCh := make(chan error, 1)
	go func() { errCh <- srv.ListenAndServe() }()
	select {
	case err := <-errCh:
		return fmt.Errorf("listen: %w", err)
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), shutdownTimeout)
		defer cancel()
		if err := srv.Shutdown(shutdownCtx); err != nil {
			return fmt.Errorf("shutdown: %w", err)
		}
		return nil
	}
}

func fail(c *gin.Context, status int, msg string) {
	c.AbortWithStatusJSON(status, gin.H{"error": msg})
}

var statuses = []struct {
	err    error
	status int
}{
	{domain.ErrInvalidInput, http.StatusBadRequest},
	{domain.ErrNotFound, http.StatusNotFound},
	{domain.ErrConflict, http.StatusConflict},
	{domain.ErrNoPaymentMethod, http.StatusPaymentRequired},
	{domain.ErrPaymentDeclined, http.StatusPaymentRequired},
	{domain.ErrGatewayUnhandled, http.StatusBadGateway},
}

// respond writes the value or maps the error; unknown errors are logged and hidden (ТЗ 4.2).
func respond(c *gin.Context, status int, value any, err error) {
	if err == nil {
		if value == nil {
			c.Status(status)
			return
		}
		c.JSON(status, value)
		return
	}
	for _, m := range statuses {
		if errors.Is(err, m.err) {
			fail(c, m.status, m.err.Error())
			return
		}
	}
	slog.Error("request failed", slog.String("path", c.FullPath()), slog.Any("error", err))
	fail(c, http.StatusInternalServerError, "internal error")
}

func bind(c *gin.Context, into any) bool {
	if err := c.ShouldBindJSON(into); err != nil {
		fail(c, http.StatusBadRequest, "invalid request body")
		return false
	}
	return true
}

func idParam(c *gin.Context) (int64, bool) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		fail(c, http.StatusBadRequest, "invalid id")
		return 0, false
	}
	return id, true
}

func intQuery(c *gin.Context, key string) int {
	n, err := strconv.Atoi(c.Query(key))
	if err != nil {
		return 0
	}
	return n
}

func userID(c *gin.Context) string { return ginauth.Claims(c).Subject }

func (s *Server) plans(c *gin.Context) {
	plans, err := s.uc.Plans(c.Request.Context(), false)
	respond(c, http.StatusOK, gin.H{"items": plans}, err)
}

func (s *Server) allPlans(c *gin.Context) {
	plans, err := s.uc.Plans(c.Request.Context(), true)
	respond(c, http.StatusOK, gin.H{"items": plans}, err)
}

func (s *Server) savePlan(c *gin.Context) {
	var p domain.Plan
	if !bind(c, &p) {
		return
	}
	p.Code = c.Param("code")
	respond(c, http.StatusNoContent, nil, s.uc.SavePlan(c.Request.Context(), p))
}

func (s *Server) deletePlan(c *gin.Context) {
	respond(c, http.StatusNoContent, nil, s.uc.DeletePlan(c.Request.Context(), c.Param("code")))
}

func (s *Server) subscription(c *gin.Context) {
	sub, err := s.uc.Subscription(c.Request.Context(), userID(c))
	respond(c, http.StatusOK, sub, err)
}

func (s *Server) subscribe(c *gin.Context) {
	var req struct {
		Plan  string `json:"plan"`
		Trial bool   `json:"trial"`
	}
	if !bind(c, &req) {
		return
	}
	sub, err := s.uc.Subscribe(c.Request.Context(), userID(c), req.Plan, req.Trial)
	respond(c, http.StatusOK, sub, err)
}

func (s *Server) cancel(c *gin.Context) {
	sub, err := s.uc.CancelAutoRenew(c.Request.Context(), userID(c))
	respond(c, http.StatusOK, sub, err)
}

func (s *Server) methods(c *gin.Context) {
	methods, err := s.uc.Methods(c.Request.Context(), userID(c))
	respond(c, http.StatusOK, gin.H{"items": methods}, err)
}

func (s *Server) addMethod(c *gin.Context) {
	var req struct {
		Token     string `json:"token"`
		Brand     string `json:"brand"`
		Last4     string `json:"last4"`
		ExpMonth  int    `json:"exp_month"`
		ExpYear   int    `json:"exp_year"`
		IsDefault bool   `json:"is_default"`
	}
	if !bind(c, &req) {
		return
	}
	m, err := s.uc.AddMethod(c.Request.Context(), domain.PaymentMethod{
		UserID: userID(c), Token: req.Token, Brand: req.Brand, Last4: req.Last4,
		ExpMonth: req.ExpMonth, ExpYear: req.ExpYear, IsDefault: req.IsDefault,
	})
	respond(c, http.StatusCreated, m, err)
}

func (s *Server) setDefaultMethod(c *gin.Context) {
	if id, ok := idParam(c); ok {
		respond(c, http.StatusNoContent, nil, s.uc.SetDefaultMethod(c.Request.Context(), userID(c), id))
	}
}

func (s *Server) editMethod(c *gin.Context) {
	id, ok := idParam(c)
	if !ok {
		return
	}
	var req struct {
		Label    *string `json:"label"`
		ExpMonth *int    `json:"exp_month"`
		ExpYear  *int    `json:"exp_year"`
	}
	if !bind(c, &req) {
		return
	}
	m, err := s.uc.EditMethod(c.Request.Context(), userID(c), id,
		domain.MethodEdit{Label: req.Label, ExpMonth: req.ExpMonth, ExpYear: req.ExpYear})
	respond(c, http.StatusOK, m, err)
}

func (s *Server) deleteMethod(c *gin.Context) {
	if id, ok := idParam(c); ok {
		respond(c, http.StatusNoContent, nil, s.uc.DeleteMethod(c.Request.Context(), userID(c), id))
	}
}

func (s *Server) history(c *gin.Context, user string) {
	items, total, err := s.uc.Transactions(c.Request.Context(), user, intQuery(c, "limit"), intQuery(c, "offset"))
	respond(c, http.StatusOK, gin.H{"items": items, "total": total}, err)
}

func (s *Server) transactions(c *gin.Context)     { s.history(c, userID(c)) }
func (s *Server) userTransactions(c *gin.Context) { s.history(c, c.Param("user")) }

// receipt downloads an electronic receipt of a successful transaction.
func (s *Server) receipt(c *gin.Context) {
	id, ok := idParam(c)
	if !ok {
		return
	}
	t, err := s.uc.Receipt(c.Request.Context(), userID(c), id)
	if err != nil {
		respond(c, http.StatusOK, nil, err)
		return
	}
	text := fmt.Sprintf("Vaca receipt No. %d\nDate: %s\nType: %s\nPlan: %s\nAmount: %d.%02d %s\nReference: %s\n",
		t.ID, t.CreatedAt.UTC().Format(time.RFC1123), t.Kind, t.PlanCode,
		t.AmountCents/centsPerUnit, t.AmountCents%centsPerUnit, t.Currency, t.GatewayRef)
	c.Header("Content-Disposition", `attachment; filename="receipt-`+strconv.FormatInt(t.ID, 10)+`.txt"`)
	c.Data(http.StatusOK, "text/plain; charset=utf-8", []byte(text))
}

func (s *Server) userSubscription(c *gin.Context) {
	sub, err := s.uc.Subscription(c.Request.Context(), c.Param("user"))
	respond(c, http.StatusOK, sub, err)
}

func (s *Server) grant(c *gin.Context) {
	var req struct {
		Days int `json:"days"`
	}
	if !bind(c, &req) {
		return
	}
	sub, err := s.uc.GrantPremium(c.Request.Context(), c.Param("user"), req.Days)
	respond(c, http.StatusOK, sub, err)
}

func (s *Server) refund(c *gin.Context) {
	id, ok := idParam(c)
	if !ok {
		return
	}
	// Without a body everything that is left of the charge is returned.
	var req struct {
		AmountCents *int64 `json:"amount_cents"`
	}
	if c.Request.ContentLength != 0 && !bind(c, &req) {
		return
	}
	var amount int64
	if req.AmountCents != nil {
		if amount = *req.AmountCents; amount <= 0 {
			fail(c, http.StatusBadRequest, "the amount must be positive")
			return
		}
	}
	t, err := s.uc.Refund(c.Request.Context(), id, amount)
	respond(c, http.StatusOK, t, err)
}

func (s *Server) stats(c *gin.Context) {
	st, err := s.uc.Stats(c.Request.Context())
	respond(c, http.StatusOK, st, err)
}
