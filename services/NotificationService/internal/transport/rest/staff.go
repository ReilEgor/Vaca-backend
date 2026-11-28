package rest

import (
	"net/http"

	"github.com/ReilEgor/Vaca/authkit/ginauth"
	"github.com/gin-gonic/gin"

	"github.com/ReilEgor/Vaca/services/NotificationService/internal/channels"
	"github.com/ReilEgor/Vaca/services/NotificationService/internal/monitor"
)

const testText = "Vaca: a test message from the administration panel."

// adminRoutes serves the channel settings and the state of the services to administrators.
func (s *Server) adminRoutes(admin *gin.RouterGroup, cfg Config) {
	only := admin.Group("", ginauth.RequireRole("admin"))
	if cfg.Channels != nil {
		only.GET("/channels", s.channelSettings(cfg.Channels))
		only.PUT("/channels", s.saveChannelSettings(cfg.Channels))
		only.POST("/channels/test", s.testChannel)
	}
	if cfg.Monitor != nil {
		only.GET("/services", serviceStatuses(cfg.Monitor))
	}
}

func (s *Server) channelSettings(manager *channels.Manager) gin.HandlerFunc {
	return func(c *gin.Context) {
		settings, err := manager.Get(c.Request.Context())
		if err != nil {
			respondError(c, err)
			return
		}
		c.JSON(http.StatusOK, settings)
	}
}

func (s *Server) saveChannelSettings(manager *channels.Manager) gin.HandlerFunc {
	return func(c *gin.Context) {
		var in channels.Settings
		if err := c.ShouldBindJSON(&in); err != nil {
			fail(c, http.StatusBadRequest, "invalid request body")
			return
		}
		if err := manager.Save(c.Request.Context(), in); err != nil {
			respondError(c, err)
			return
		}
		c.Status(http.StatusNoContent)
	}
}

// testChannel sends a message to the chat linked by the administrator who asks.
func (s *Server) testChannel(c *gin.Context) {
	if err := s.uc.SendTest(c.Request.Context(), ginauth.Claims(c).Subject, testText); err != nil {
		respondError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

func serviceStatuses(m *monitor.Monitor) gin.HandlerFunc {
	return func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"items": m.Statuses()})
	}
}
