// Package rest is the HTTP transport of the NotificationService.
package rest

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/ReilEgor/Vaca/authkit"
	"github.com/ReilEgor/Vaca/authkit/ginauth"
	"github.com/gin-gonic/gin"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	"github.com/ReilEgor/Vaca/services/NotificationService/internal/channels"
	"github.com/ReilEgor/Vaca/services/NotificationService/internal/domain"
	"github.com/ReilEgor/Vaca/services/NotificationService/internal/monitor"
)

const (
	readHeaderTimeout = 5 * time.Second
	shutdownTimeout   = 10 * time.Second
)

// Bot is what the Telegram webhook needs.
type Bot interface {
	LinkTelegram(ctx context.Context, code string, chatID int64) error
}

// Config holds the secrets of the transport; an empty secret closes the matching route.
type Config struct {
	// Channels, Monitor and Audit are optional.
	Channels      *channels.Manager
	Monitor       *monitor.Monitor
	Audit         ginauth.Recorder
	InternalToken string
	WebhookSecret string
}

// Server serves the REST API of the service.
type Server struct {
	engine *gin.Engine
	uc     domain.Notifier
	bot    Bot
	sender domain.Sender
}

// NewServer wires the routes.
func NewServer(uc domain.Notifier, verifier authkit.Verifier, bot Bot, sender domain.Sender, cfg Config) *Server {
	s := &Server{engine: gin.New(), uc: uc, bot: bot, sender: sender}
	s.engine.Use(gin.Recovery(), ginauth.Audit(cfg.Audit))
	s.engine.GET("/metrics", gin.WrapH(promhttp.Handler()))
	s.engine.GET("/health", func(c *gin.Context) { c.JSON(http.StatusOK, gin.H{"status": "ok"}) })

	api := s.engine.Group("/api/v1/notifications", ginauth.Authenticate(verifier))
	api.GET("", s.history)

	admin := api.Group("/admin", ginauth.RequireRole(authkit.RoleManager))
	admin.GET("/log", s.journal)
	admin.GET("/stats", s.stats)
	admin.POST("/:id/resend", s.resend)
	admin.POST("/broadcast", s.broadcast)
	admin.GET("/templates/:name", s.getTemplate)
	admin.PUT("/templates/:name", s.saveTemplate)
	s.adminRoutes(admin, cfg)

	s.engine.POST("/internal/notify", requireSecret("X-Internal-Token", cfg.InternalToken), s.notify)
	s.engine.POST("/telegram/webhook",
		requireSecret("X-Telegram-Bot-Api-Secret-Token", cfg.WebhookSecret), s.webhook)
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

func requireSecret(header, secret string) gin.HandlerFunc {
	return func(c *gin.Context) {
		if secret == "" || subtle.ConstantTimeCompare([]byte(c.GetHeader(header)), []byte(secret)) != 1 {
			fail(c, http.StatusUnauthorized, "invalid secret")
			return
		}
		c.Next()
	}
}

func fail(c *gin.Context, status int, msg string) {
	c.AbortWithStatusJSON(status, gin.H{"error": msg})
}

// respondError maps domain errors; unknown ones are logged and hidden from the client (ТЗ 4.2).
func respondError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, domain.ErrInvalidInput):
		fail(c, http.StatusBadRequest, err.Error())
	case errors.Is(err, domain.ErrNotFound):
		fail(c, http.StatusNotFound, "not found")
	default:
		slog.Error("request failed", slog.String("path", c.FullPath()), slog.Any("error", err))
		fail(c, http.StatusInternalServerError, "internal error")
	}
}

func intQuery(c *gin.Context, key string) int {
	n, err := strconv.Atoi(c.Query(key))
	if err != nil {
		return 0
	}
	return n
}

func (s *Server) history(c *gin.Context) {
	items, total, err := s.uc.History(c.Request.Context(), ginauth.Claims(c).Subject,
		intQuery(c, "limit"), intQuery(c, "offset"))
	if err != nil {
		respondError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"items": items, "total": total})
}

func (s *Server) journal(c *gin.Context) {
	items, total, err := s.uc.Log(c.Request.Context(), domain.LogFilter{
		UserID: c.Query("user_id"),
		Status: domain.Status(c.Query("status")),
		Limit:  intQuery(c, "limit"),
		Offset: intQuery(c, "offset"),
	})
	if err != nil {
		respondError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"items": items, "total": total})
}

func (s *Server) stats(c *gin.Context) {
	st, err := s.uc.Stats(c.Request.Context())
	if err != nil {
		respondError(c, err)
		return
	}
	c.JSON(http.StatusOK, st)
}

func (s *Server) resend(c *gin.Context) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		fail(c, http.StatusBadRequest, "invalid id")
		return
	}
	if err = s.uc.Resend(c.Request.Context(), id); err != nil {
		respondError(c, err)
		return
	}
	c.Status(http.StatusAccepted)
}

func (s *Server) broadcast(c *gin.Context) {
	var req struct {
		Plan  string `json:"plan"`
		Title string `json:"title"`
		Body  string `json:"body"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		fail(c, http.StatusBadRequest, "invalid request body")
		return
	}
	queued, err := s.uc.Broadcast(c.Request.Context(), req.Plan, req.Title, req.Body)
	if err != nil {
		respondError(c, err)
		return
	}
	c.JSON(http.StatusAccepted, gin.H{"queued": queued})
}

func (s *Server) getTemplate(c *gin.Context) {
	t, err := s.uc.GetTemplate(c.Request.Context(), c.Param("name"))
	if err != nil {
		respondError(c, err)
		return
	}
	c.JSON(http.StatusOK, t)
}

func (s *Server) saveTemplate(c *gin.Context) {
	var req struct {
		Body string `json:"body"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		fail(c, http.StatusBadRequest, "invalid request body")
		return
	}
	t, err := s.uc.SaveTemplate(c.Request.Context(), c.Param("name"), req.Body)
	if err != nil {
		respondError(c, err)
		return
	}
	c.JSON(http.StatusOK, t)
}

func (s *Server) notify(c *gin.Context) {
	var req struct {
		UserID   string      `json:"user_id"`
		Type     domain.Type `json:"type"`
		DedupKey string      `json:"dedup_key"`
		Title    string      `json:"title"`
		Body     string      `json:"body"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		fail(c, http.StatusBadRequest, "invalid request body")
		return
	}
	if err := s.uc.Notify(c.Request.Context(), req.UserID, req.Type, req.DedupKey, req.Title, req.Body); err != nil {
		respondError(c, err)
		return
	}
	c.Status(http.StatusAccepted)
}

type update struct {
	Message struct {
		Text string `json:"text"`
		Chat struct {
			ID   int64  `json:"id"`
			Type string `json:"type"`
		} `json:"chat"`
	} `json:"message"`
}

// webhook handles "/start CODE" or a bare code sent to the bot. It answers 200 even for a bad code,
// otherwise Telegram would redeliver the update forever.
func (s *Server) webhook(c *gin.Context) {
	var u update
	if err := c.ShouldBindJSON(&u); err != nil {
		fail(c, http.StatusBadRequest, "invalid update")
		return
	}
	chat := u.Message.Chat
	code := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(u.Message.Text), "/start"))
	if chat.ID == 0 || chat.Type != "private" {
		c.Status(http.StatusOK)
		return
	}
	reply := "Send the code shown in your Vaca profile to link this chat."
	if code != "" {
		switch err := s.bot.LinkTelegram(c.Request.Context(), code, chat.ID); {
		case err == nil:
			reply = "Done! This chat will receive your Vaca notifications."
		case errors.Is(err, domain.ErrInvalidInput):
			reply = "The code is invalid or expired. Generate a new one in your profile."
		default:
			respondError(c, err) // 500 makes Telegram retry later
			return
		}
	}
	if err := s.sender.Send(c.Request.Context(), chat.ID, reply); err != nil {
		slog.Warn("bot reply failed", slog.Any("error", err))
	}
	c.Status(http.StatusOK)
}
