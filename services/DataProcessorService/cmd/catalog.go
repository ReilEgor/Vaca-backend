package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/caarlos0/env/v11"
	amqp "github.com/rabbitmq/amqp091-go"

	"github.com/ReilEgor/Vaca/authkit"
	"github.com/ReilEgor/Vaca/services/DataProcessorService/internal/catalog"
	"github.com/ReilEgor/Vaca/services/DataProcessorService/internal/config"
)

const (
	apiAddr           = ":8080"
	readHeaderTimeout = 5 * time.Second
	archiveInterval   = time.Hour
)

// startCatalog serves the catalog and analytics API (and /metrics) and archives stale vacancies.
func startCatalog(ctx context.Context, store *catalog.Store, rabbitURL config.RabbitURL) error {
	var cfg config.Catalog
	if err := env.Parse(&cfg); err != nil {
		return fmt.Errorf("load catalog config: %w", err)
	}
	rates, err := newRates()
	if err != nil {
		return err
	}
	verifier, err := authkit.NewKeycloakVerifier(ctx, cfg.KeycloakJWKSURL, cfg.KeycloakIssuer)
	if err != nil {
		return fmt.Errorf("keycloak verifier: %w", err)
	}
	server := &http.Server{
		Addr: apiAddr, Handler: catalog.NewHandler(store, rates, verifier), ReadHeaderTimeout: readHeaderTimeout,
	}
	go func() {
		if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			slog.Error("catalog api failed", slog.Any("error", err))
		}
	}()
	context.AfterFunc(ctx, func() {
		if err := server.Close(); err != nil {
			slog.Warn("closing the catalog api failed", slog.Any("error", err))
		}
	})
	go archiveStale(ctx, store, cfg.ArchiveAfter)
	return consumeRuns(ctx, store, rabbitURL)
}

// consumeRuns reads the scraper journal on its own connection.
func consumeRuns(ctx context.Context, store *catalog.Store, rabbitURL config.RabbitURL) error {
	conn, err := amqp.Dial(string(rabbitURL))
	if err != nil {
		return fmt.Errorf("connect rabbitmq for the journal: %w", err)
	}
	ch, err := conn.Channel()
	if err != nil {
		return errors.Join(fmt.Errorf("open journal channel: %w", err), conn.Close())
	}
	context.AfterFunc(ctx, func() {
		if err := conn.Close(); err != nil {
			slog.Debug("closing the journal connection failed", slog.Any("error", err))
		}
	})
	go func() {
		if err := catalog.ConsumeRuns(ctx, ch, store); err != nil {
			slog.Error("scraper journal consumer stopped", slog.Any("error", err))
		}
	}()
	return nil
}

func archiveStale(ctx context.Context, store *catalog.Store, after time.Duration) {
	ticker := time.NewTicker(archiveInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		n, err := store.ArchiveStale(ctx, time.Now().Add(-after))
		if err != nil {
			slog.Error("archiving failed", slog.Any("error", err))
		} else if n > 0 {
			slog.Info("stale vacancies archived", slog.Int64("count", n))
		}
	}
}
