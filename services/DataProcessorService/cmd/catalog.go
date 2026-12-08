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
	"github.com/ReilEgor/Vaca/authkit/ginauth"
	"github.com/ReilEgor/Vaca/services/DataProcessorService/internal/catalog"
	"github.com/ReilEgor/Vaca/services/DataProcessorService/internal/config"
)

const (
	apiAddr           = ":8080"
	readHeaderTimeout = 5 * time.Second
	archiveInterval   = time.Hour
	// refreshCheck is how often the schedule of the statistics is looked at; the rules set the interval.
	refreshCheck = time.Minute
	// searchSync is how often the changed vacancies are copied to the search index.
	searchSync = time.Minute
)

// startCatalog serves the catalog and analytics API (and /metrics) and archives stale vacancies.
func startCatalog(
	ctx context.Context,
	store *catalog.Store,
	rabbitURL config.RabbitURL,
	search catalog.Searcher,
) error {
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
	conn, err := consumeRuns(ctx, store, rabbitURL)
	if err != nil {
		return err
	}
	server := &http.Server{
		Addr: apiAddr,
		Handler: catalog.NewHandler(store, catalog.NewQueueDispatcher(conn), rates, verifier,
			ginauth.UserServiceRecorder(cfg.UserServiceURL, cfg.InternalToken)),
		ReadHeaderTimeout: readHeaderTimeout,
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
	if search != nil {
		store.UseSearcher(search)
		go store.SyncSearch(ctx, searchSync)
	}
	go archiveStale(ctx, store, cfg.ArchiveAfter)
	go refreshStatistics(ctx, store)
	return nil
}

// consumeRuns reads the scraper journal on its own connection, which also carries the new tasks.
func consumeRuns(ctx context.Context, store *catalog.Store, rabbitURL config.RabbitURL) (*amqp.Connection, error) {
	conn, err := amqp.Dial(string(rabbitURL))
	if err != nil {
		return nil, fmt.Errorf("connect rabbitmq for the journal: %w", err)
	}
	ch, err := conn.Channel()
	if err != nil {
		return nil, errors.Join(fmt.Errorf("open journal channel: %w", err), conn.Close())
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
	return conn, nil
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

// refreshStatistics recalculates the analytics at the start and then on the schedule of the rules.
func refreshStatistics(ctx context.Context, store *catalog.Store) {
	if err := store.Refresh(ctx); err != nil {
		slog.Error("recalculating the statistics failed", slog.Any("error", err))
	}
	ticker := time.NewTicker(refreshCheck)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		if done, err := store.RefreshIfDue(ctx); err != nil {
			slog.Error("recalculating the statistics failed", slog.Any("error", err))
		} else if done {
			slog.Info("statistics recalculated")
		}
	}
}
