// Package postgres implements the repositories of the UserService on PostgreSQL.
package postgres

import (
	"context"
	"embed"
	"errors"
	"fmt"

	"github.com/ReilEgor/Vaca/dbkit"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed migrations/*.up.sql
var migrationFiles embed.FS

// schema keeps the bookkeeping name used before the runner moved to dbkit.
var schema = dbkit.Schema{Files: migrationFiles, Table: "user_service_schema_migrations", LockKey: 7_245_001}

// NewPostgresDB opens the pool, applies the migrations and returns the pool with its cleanup function.
func NewPostgresDB(ctx context.Context, dsn string) (*pgxpool.Pool, func(), error) {
	pool, cleanup, err := dbkit.Open(ctx, dsn, schema)
	if err != nil {
		return nil, nil, fmt.Errorf("user database: %w", err)
	}
	return pool, cleanup, nil
}

// NewProfileRepository builds the account repository.
func NewProfileRepository(db *pgxpool.Pool) *ProfileRepository { return &ProfileRepository{db: db} }

// NewPreferenceRepository builds the settings and subscriptions repository.
func NewPreferenceRepository(db *pgxpool.Pool) *PreferenceRepository {
	return &PreferenceRepository{db: db}
}

// NewLibraryRepository builds the saved list and view history repository.
func NewLibraryRepository(db *pgxpool.Pool) *LibraryRepository { return &LibraryRepository{db: db} }

// NewTelegramRepository builds the Telegram binding repository.
func NewTelegramRepository(db *pgxpool.Pool) *TelegramRepository { return &TelegramRepository{db: db} }

// NewActivityRepository builds the audit repository.
func NewActivityRepository(db *pgxpool.Pool) *ActivityRepository { return &ActivityRepository{db: db} }

// mapErr converts driver errors to domain errors.
func mapErr(err, notFound error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return notFound
	}
	return err
}

// ensureAffected turns "no row changed" into the given not-found error.
func ensureAffected(tag pgconn.CommandTag, notFound error) error {
	if tag.RowsAffected() == 0 {
		return notFound
	}
	return nil
}
