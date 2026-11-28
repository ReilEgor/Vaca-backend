package rest

import (
	"net/http"

	"github.com/ReilEgor/Vaca/authkit/ginauth"
	"github.com/gin-gonic/gin"

	"github.com/ReilEgor/Vaca/services/PaymentService/internal/gateway"
)

type options struct {
	audit   ginauth.Recorder
	gateway *gateway.Manager
}

// Option adds an optional part to the server.
type Option func(*options)

// WithAudit records the changes the staff makes.
func WithAudit(record ginauth.Recorder) Option { return func(o *options) { o.audit = record } }

// WithGateway lets administrators configure the payment gateway.
func WithGateway(manager *gateway.Manager) Option { return func(o *options) { o.gateway = manager } }

func gatewayRoutes(admin *gin.RouterGroup, manager *gateway.Manager) {
	if manager == nil {
		return
	}
	admin.GET("/gateway", func(c *gin.Context) {
		settings, err := manager.Get(c.Request.Context())
		respond(c, http.StatusOK, settings, err)
	})
	admin.PUT("/gateway", func(c *gin.Context) {
		var in gateway.Settings
		if bind(c, &in) {
			respond(c, http.StatusNoContent, nil, manager.Save(c.Request.Context(), in))
		}
	})
}
