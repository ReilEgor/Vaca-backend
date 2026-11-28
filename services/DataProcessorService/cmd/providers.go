package main

import (
	"context"
	"fmt"

	"github.com/caarlos0/env/v11"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ReilEgor/Vaca/dbkit"
	"github.com/ReilEgor/Vaca/services/DataProcessorService/internal/catalog"
	"github.com/ReilEgor/Vaca/services/DataProcessorService/internal/config"
)

// newPool opens the database and applies the vacancy migrations.
func newPool(ctx context.Context, dsn string) (*pgxpool.Pool, func(), error) {
	pool, cleanup, err := dbkit.Open(ctx, dsn, catalog.Schema)
	if err != nil {
		return nil, nil, fmt.Errorf("vacancy database: %w", err)
	}
	return pool, cleanup, nil
}

// newRates reads the exchange rates from the environment; they only affect salary statistics.
func newRates() (catalog.Rates, error) {
	var cfg config.Catalog
	if err := env.Parse(&cfg); err != nil {
		return catalog.Rates{}, fmt.Errorf("load rates: %w", err)
	}
	return catalog.Rates{UAHPerUSD: cfg.UAHPerUSD, EURToUSD: cfg.EURToUSD}, nil
}
