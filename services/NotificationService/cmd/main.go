// Command notification-service matches new vacancies against user filters and delivers Telegram messages.
package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/ReilEgor/Vaca/authkit"
	"github.com/ReilEgor/Vaca/authkit/ginauth"
	"github.com/ReilEgor/Vaca/dbkit"
	"github.com/caarlos0/env/v11"
	"golang.org/x/sync/errgroup"

	"github.com/ReilEgor/Vaca/services/NotificationService/internal/bot"
	"github.com/ReilEgor/Vaca/services/NotificationService/internal/broker/rabbitmq"
	"github.com/ReilEgor/Vaca/services/NotificationService/internal/channels"
	"github.com/ReilEgor/Vaca/services/NotificationService/internal/clients"
	"github.com/ReilEgor/Vaca/services/NotificationService/internal/config"
	"github.com/ReilEgor/Vaca/services/NotificationService/internal/domain"
	"github.com/ReilEgor/Vaca/services/NotificationService/internal/monitor"
	"github.com/ReilEgor/Vaca/services/NotificationService/internal/repository/postgres"
	"github.com/ReilEgor/Vaca/services/NotificationService/internal/transport/rest"
	"github.com/ReilEgor/Vaca/services/NotificationService/internal/usecase"
)

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo})))

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := run(ctx)
	stop()
	if err != nil {
		slog.Error("notification service stopped", slog.Any("error", err))
		os.Exit(1)
	}
}

func run(ctx context.Context) error {
	var cfg config.Config
	if err := env.Parse(&cfg); err != nil {
		return fmt.Errorf("load config: %w", err)
	}

	repo, closeDB, err := postgres.Open(ctx, cfg.DSN)
	if err != nil {
		return fmt.Errorf("open database: %w", err)
	}
	defer closeDB()

	conn, closeConn, err := rabbitmq.NewRabbitMQConn(rabbitmq.URL(cfg.RabbitURL))
	if err != nil {
		return fmt.Errorf("connect rabbitmq: %w", err)
	}
	defer closeConn()
	channel, closeChannel, err := rabbitmq.NewRabbitMQChannel(conn)
	if err != nil {
		return fmt.Errorf("open channel: %w", err)
	}
	defer closeChannel()

	verifier, err := authkit.NewKeycloakVerifier(ctx, cfg.KeycloakJWKSURL, cfg.KeycloakIssuer)
	if err != nil {
		return fmt.Errorf("keycloak verifier: %w", err)
	}

	secrets, err := dbkit.NewSecrets(cfg.SettingsKey)
	if err != nil {
		return fmt.Errorf("settings key: %w", err)
	}
	if cfg.TelegramToken == "" {
		slog.Warn("TELEGRAM_BOT_TOKEN is empty: messages are only logged until a token is saved in the settings")
	}
	// The token and the limits can be changed by an administrator while the service runs.
	sender := channels.NewManager(repo, secrets, cfg.TelegramToken, func(token string) domain.Sender {
		return clients.NewTelegram(cfg.TelegramAPIURL, token)
	}, clients.LogSender{})

	users := clients.NewUserService(cfg.UserServiceURL, cfg.InternalToken)
	notifier := usecase.NewNotifier(repo, users, sender, usecase.Options{
		PerUserHourlyLimit: cfg.PerUserHourlyLimit,
		MaxAttempts:        cfg.MaxAttempts,
		RetryBase:          cfg.RetryBase,
		Lease:              cfg.Lease,
		BatchSize:          cfg.BatchSize,
		DigestSize:         cfg.DigestSize,
		Limits:             sender.Limits,
	})
	health := monitor.New(monitor.ParseTargets(cfg.MonitorTargets), func(ctx context.Context, s monitor.Status) {
		title, body := "Service is down: "+s.Name, s.Error
		if s.Healthy {
			title, body = "Service is back: "+s.Name, "It answers again."
		}
		if notifyErr := notifier.NotifyAdmins(ctx, "monitor:"+s.Name, title, body); notifyErr != nil {
			slog.Error("cannot tell the administrators", slog.Any("error", notifyErr))
		}
	})
	server := rest.NewServer(notifier, verifier, users, sender, rest.Config{
		InternalToken: cfg.InternalToken,
		WebhookSecret: cfg.TelegramWebhookSecret,
		Channels:      sender,
		BotName: func(ctx context.Context) (string, error) {
			token, tokenErr := sender.BotToken(ctx)
			if tokenErr != nil {
				return "", fmt.Errorf("read the bot token: %w", tokenErr)
			}
			if token == "" {
				return "", nil
			}
			name, nameErr := clients.NewTelegram(cfg.TelegramAPIURL, token).Username(ctx)
			if nameErr != nil {
				return "", fmt.Errorf("ask for the name of the bot: %w", nameErr)
			}
			return name, nil
		},
		Monitor: health,
		Audit:   ginauth.UserServiceRecorder(cfg.UserServiceURL, cfg.InternalToken),
	})
	subscriber := rabbitmq.NewSubscriber(channel, cfg.Queue, notifier.HandleVacancies)

	group, groupCtx := errgroup.WithContext(ctx)
	group.Go(func() error { return server.Run(groupCtx, cfg.HTTPPort) })
	group.Go(func() error { return subscriber.Listen(groupCtx) })
	group.Go(func() error {
		notifier.Run(groupCtx, cfg.DispatchInterval)
		return nil
	})
	if cfg.TelegramPolling {
		poller := bot.NewPoller(cfg.TelegramAPIURL, sender.BotToken, func(ctx context.Context, u bot.Update) error {
			return bot.Handle(ctx, users, sender, u)
		})
		group.Go(func() error {
			poller.Run(groupCtx)
			return nil
		})
	}
	group.Go(func() error {
		health.Run(groupCtx, cfg.MonitorInterval)
		return nil
	})
	if err = group.Wait(); err != nil {
		return fmt.Errorf("run: %w", err)
	}
	return nil
}
