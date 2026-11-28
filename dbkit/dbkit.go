// Package dbkit opens PostgreSQL pools and applies embedded migrations; it is shared by the services.
package dbkit

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	maxConns        = 20
	maxConnIdleTime = 30 * time.Second
	healthCheck     = time.Minute
)

// Schema describes the migrations of one service. Every service keeps its own bookkeeping table
// and lock key, so several services can share a database.
type Schema struct {
	// Files holds a "migrations" directory with <version>_<name>.up.sql files.
	Files fs.FS
	// Table records the applied versions; it must be a constant identifier.
	Table string
	// LockKey serializes concurrent starts of several replicas.
	LockKey int64
}

// Open connects, applies the migrations and returns the pool with its cleanup function.
func Open(ctx context.Context, dsn string, s Schema) (*pgxpool.Pool, func(), error) {
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return nil, nil, fmt.Errorf("parse dsn: %w", err)
	}
	cfg.MaxConns = maxConns
	cfg.MaxConnIdleTime = maxConnIdleTime
	cfg.HealthCheckPeriod = healthCheck

	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, nil, fmt.Errorf("open db: %w", err)
	}
	if err = pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, nil, fmt.Errorf("ping db: %w", err)
	}
	if err = Migrate(ctx, pool, s); err != nil {
		pool.Close()
		return nil, nil, err
	}
	return pool, pool.Close, nil
}

// Rollback aborts a transaction that was not committed; "already closed" is the normal case after a commit.
func Rollback(ctx context.Context, tx pgx.Tx) {
	if err := tx.Rollback(context.WithoutCancel(ctx)); err != nil && !errors.Is(err, pgx.ErrTxClosed) {
		slog.Warn("transaction rollback failed", slog.Any("error", err))
	}
}

type migration struct {
	version int
	name    string
	sql     string
}

// Migrate applies every *.up.sql that has not been applied yet, in version order.
func Migrate(ctx context.Context, pool *pgxpool.Pool, s Schema) error {
	migs, err := load(s.Files)
	if err != nil {
		return err
	}

	conn, err := pool.Acquire(ctx)
	if err != nil {
		return fmt.Errorf("acquire connection: %w", err)
	}
	defer conn.Release()

	if _, err = conn.Exec(ctx, "SELECT pg_advisory_lock($1)", s.LockKey); err != nil {
		return fmt.Errorf("lock migrations: %w", err)
	}
	defer func() {
		_, uErr := conn.Exec(context.WithoutCancel(ctx), "SELECT pg_advisory_unlock($1)", s.LockKey)
		if uErr != nil {
			slog.Warn("failed to release migration lock", slog.Any("error", uErr))
		}
	}()

	ddl := "CREATE TABLE IF NOT EXISTS " + s.Table +
		" (version INT PRIMARY KEY, applied_at TIMESTAMPTZ NOT NULL DEFAULT NOW())"
	if _, err = conn.Exec(ctx, ddl); err != nil {
		return fmt.Errorf("create migrations table: %w", err)
	}

	for _, m := range migs {
		var done bool
		err = conn.QueryRow(ctx,
			"SELECT EXISTS (SELECT 1 FROM "+s.Table+" WHERE version = $1)", m.version).Scan(&done)
		if err != nil {
			return fmt.Errorf("check migration %s: %w", m.name, err)
		}
		if done {
			continue
		}
		if err = apply(ctx, pool, s.Table, m); err != nil {
			return err
		}
		slog.Info("migration applied", slog.String("name", m.name))
	}
	return nil
}

func apply(ctx context.Context, pool *pgxpool.Pool, table string, m migration) error {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin migration %s: %w", m.name, err)
	}
	defer Rollback(ctx, tx)

	if _, err = tx.Exec(ctx, m.sql); err != nil {
		return fmt.Errorf("apply migration %s: %w", m.name, err)
	}
	if _, err = tx.Exec(ctx, "INSERT INTO "+table+" (version) VALUES ($1)", m.version); err != nil {
		return fmt.Errorf("record migration %s: %w", m.name, err)
	}
	if err = tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit migration %s: %w", m.name, err)
	}
	return nil
}

func load(fsys fs.FS) ([]migration, error) {
	names, err := fs.Glob(fsys, "migrations/*.up.sql")
	if err != nil {
		return nil, fmt.Errorf("list migrations: %w", err)
	}
	migs := make([]migration, 0, len(names))
	for _, path := range names {
		name := strings.TrimPrefix(path, "migrations/")
		prefix, _, ok := strings.Cut(name, "_")
		if !ok {
			return nil, fmt.Errorf("migration %q has no version prefix", name)
		}
		version, convErr := strconv.Atoi(prefix)
		if convErr != nil {
			return nil, fmt.Errorf("migration %q has a bad version: %w", name, convErr)
		}
		body, rErr := fs.ReadFile(fsys, path)
		if rErr != nil {
			return nil, fmt.Errorf("read migration %q: %w", name, rErr)
		}
		migs = append(migs, migration{version: version, name: name, sql: string(body)})
	}
	sort.Slice(migs, func(i, j int) bool { return migs[i].version < migs[j].version })
	return migs, nil
}
