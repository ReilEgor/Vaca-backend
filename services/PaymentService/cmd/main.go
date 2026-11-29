// Command payment-service manages tariff plans, subscriptions and payments.
package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/ReilEgor/Vaca/authkit"
	"github.com/ReilEgor/Vaca/authkit/ginauth"
	"github.com/ReilEgor/Vaca/dbkit"
	"github.com/caarlos0/env/v11"
	"golang.org/x/sync/errgroup"

	"github.com/ReilEgor/Vaca/services/PaymentService/internal/clients"
	"github.com/ReilEgor/Vaca/services/PaymentService/internal/config"
	"github.com/ReilEgor/Vaca/services/PaymentService/internal/gateway"
	"github.com/ReilEgor/Vaca/services/PaymentService/internal/liqpay"
	"github.com/ReilEgor/Vaca/services/PaymentService/internal/repository/postgres"
	"github.com/ReilEgor/Vaca/services/PaymentService/internal/transport/rest"
	"github.com/ReilEgor/Vaca/services/PaymentService/internal/usecase"
)

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo})))

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := run(ctx)
	stop()
	if err != nil {
		slog.Error("payment service stopped", slog.Any("error", err))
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

	verifier, err := authkit.NewKeycloakVerifier(ctx, cfg.KeycloakJWKSURL, cfg.KeycloakIssuer)
	if err != nil {
		return fmt.Errorf("keycloak verifier: %w", err)
	}

	secrets, err := dbkit.NewSecrets(cfg.SettingsKey)
	if err != nil {
		return fmt.Errorf("settings key: %w", err)
	}
	settings := gateway.NewManager(repo, secrets)

	callbackURL := ""
	if cfg.PublicAPIURL != "" {
		callbackURL = strings.TrimRight(cfg.PublicAPIURL, "/") + "/api/v1/billing/liqpay/callback"
	}
	hosted := liqpay.NewClient(settings, cfg.LiqPayURL, callbackURL,
		strings.TrimRight(cfg.SiteURL, "/")+"/profile/billing")
	router := gateway.Router{Sandbox: clients.SandboxGateway{}, LiqPay: hosted}
	billing := usecase.NewBilling(repo, gateway.Guard{Gateway: router, Settings: settings},
		clients.NewAccounts(cfg.UserServiceURL, cfg.InternalToken),
		clients.NewReminders(cfg.NotificationServiceURL, cfg.InternalToken)).WithCheckouts(hosted)
	server := rest.NewServer(billing, verifier, rest.WithGateway(settings),
		rest.WithAudit(ginauth.UserServiceRecorder(cfg.UserServiceURL, cfg.InternalToken)))

	group, groupCtx := errgroup.WithContext(ctx)
	group.Go(func() error { return server.Run(groupCtx, cfg.HTTPPort) })
	group.Go(func() error {
		billing.Run(groupCtx, cfg.JobInterval)
		return nil
	})
	if err = group.Wait(); err != nil {
		return fmt.Errorf("run: %w", err)
	}
	return nil
}
