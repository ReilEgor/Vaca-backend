package main

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/caarlos0/env/v11"

	_ "github.com/ReilEgor/Vaca/pkg"

	"github.com/ReilEgor/Vaca/services/DataProcessorService/internal/catalog"
	"github.com/ReilEgor/Vaca/services/DataProcessorService/internal/config"
	"github.com/ReilEgor/Vaca/services/DataProcessorService/internal/transport/searchClient"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{
		Level: slog.LevelDebug,
	}))
	slog.SetDefault(logger)
	logger = slog.With(slog.String("service", "main"))

	var cfg config.Config
	if err := env.Parse(&cfg); err != nil {
		logger.Error("failed to load config",
			slog.Any("error", err),
		)
		os.Exit(1)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	app, cleanup, err := InitializeApp(ctx,
		cfg.DSN,
		config.RabbitURL(cfg.RabbitURL),
		config.SubscriberQueueName(cfg.SubscriberQueueName),
		logger,
		config.StateClientAddr(cfg.StateServiceAddress),
		config.SearchClientAddr(cfg.SearchServiceAddress),
		config.PublisherQueueName(cfg.PublisherQueueName),
	)
	if err != nil {
		logger.Error("failed to initialize app",
			slog.Any("error", err),
		)
		os.Exit(1)
	}

	defer cleanup()

	// Not fatal: the vacancies keep the technologies they had.
	if changed, err := app.Catalog.Retag(ctx); err != nil {
		logger.Warn("failed to update the technologies of the vacancies", slog.Any("error", err))
	} else if changed > 0 {
		logger.Info("updated the technologies of the vacancies", slog.Int("count", changed))
	}

	// The search page asks Elasticsearch through SearchService; without it the catalog searches by itself.
	var search catalog.Searcher
	if client := searchClient.NewSearchClient(config.SearchClientAddr(cfg.SearchServiceAddress)); client != nil {
		search = client
	}
	if err := startCatalog(ctx, app.Catalog, config.RabbitURL(cfg.RabbitURL), search); err != nil {
		logger.Error("failed to start the catalog api", slog.Any("error", err))
		cleanup()
		os.Exit(1)
	}

	logger.Debug("data-processor service is starting")
	go func() {
		logger.Debug("starting subscriber")
		err := app.Subscriber.Listen(ctx)
		if err != nil {
			logger.Error("subscriber stopped with error",
				slog.Any("error", err),
			)
			return
		}
	}()

	<-ctx.Done()
	logger.Debug("shutting down gracefully")
}
