package catalog

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

const (
	maxSample         = 100
	maxSalaryBound    = 1_000_000
	maxRefreshMinutes = 24 * 60
	maxExcluded       = 20
)

// Rules say how the statistics are aggregated.
type Rules struct {
	// MinSample is how many salaries a group needs before its median is shown.
	MinSample       int      `json:"min_sample"`
	SalaryFloor     int      `json:"salary_floor_usd"`
	SalaryCeiling   int      `json:"salary_ceiling_usd"`
	ExcludedSources []string `json:"excluded_sources"`
	IncludeArchived bool     `json:"include_archived"`
	RefreshMinutes  int      `json:"refresh_minutes"`
	// RefreshedAt is when the statistics were last recalculated; it cannot be set.
	RefreshedAt time.Time `json:"refreshed_at"`
}

// Validate rejects rules that would make the statistics meaningless.
func (r Rules) Validate() error {
	switch {
	case r.MinSample < 1 || r.MinSample > maxSample:
		return fmt.Errorf("%w: min_sample must be from 1 to %d", ErrInvalidInput, maxSample)
	case r.SalaryFloor < 0 || r.SalaryCeiling <= r.SalaryFloor || r.SalaryCeiling > maxSalaryBound:
		return fmt.Errorf("%w: the salary bounds must satisfy 0 <= floor < ceiling <= %d",
			ErrInvalidInput, maxSalaryBound)
	case r.RefreshMinutes < 1 || r.RefreshMinutes > maxRefreshMinutes:
		return fmt.Errorf("%w: refresh_minutes must be from 1 to %d", ErrInvalidInput, maxRefreshMinutes)
	case len(r.ExcludedSources) > maxExcluded:
		return fmt.Errorf("%w: at most %d excluded sources", ErrInvalidInput, maxExcluded)
	}
	return nil
}

// Rules returns the current aggregation rules.
func (s *Store) Rules(ctx context.Context) (*Rules, error) {
	rows, err := s.db.Query(ctx, `
		SELECT min_sample, salary_floor, salary_ceiling, excluded_sources, include_archived,
		       refresh_minutes, refreshed_at
		FROM analytics_rules`)
	if err != nil {
		return nil, fmt.Errorf("read rules: %w", err)
	}
	rules, err := pgx.CollectExactlyOneRow(rows, pgx.RowToAddrOfStructByPos[Rules])
	if err != nil {
		return nil, fmt.Errorf("collect rules: %w", err)
	}
	return rules, nil
}

// SaveRules stores the rules and recalculates the statistics with them at once.
func (s *Store) SaveRules(ctx context.Context, r Rules) error {
	if err := r.Validate(); err != nil {
		return err
	}
	if r.ExcludedSources == nil {
		r.ExcludedSources = []string{}
	}
	_, err := s.db.Exec(ctx, `
		UPDATE analytics_rules SET min_sample = $1, salary_floor = $2, salary_ceiling = $3,
		       excluded_sources = $4, include_archived = $5, refresh_minutes = $6`,
		r.MinSample, r.SalaryFloor, r.SalaryCeiling, r.ExcludedSources, r.IncludeArchived, r.RefreshMinutes)
	if err != nil {
		return fmt.Errorf("save rules: %w", err)
	}
	return s.Refresh(ctx)
}

// Refresh recalculates the statistics.
func (s *Store) Refresh(ctx context.Context) error {
	if _, err := s.db.Exec(ctx, `REFRESH MATERIALIZED VIEW CONCURRENTLY analytics_vacancies`); err != nil {
		return fmt.Errorf("recalculate statistics: %w", err)
	}
	if _, err := s.db.Exec(ctx, `UPDATE analytics_rules SET refreshed_at = NOW()`); err != nil {
		return fmt.Errorf("note the recalculation: %w", err)
	}
	return nil
}

// RefreshIfDue recalculates when the interval of the rules has passed and reports whether it did.
func (s *Store) RefreshIfDue(ctx context.Context) (bool, error) {
	var due bool
	err := s.db.QueryRow(ctx,
		`SELECT refreshed_at <= NOW() - make_interval(mins => refresh_minutes) FROM analytics_rules`).Scan(&due)
	if err != nil {
		return false, fmt.Errorf("check the schedule: %w", err)
	}
	if !due {
		return false, nil
	}
	return true, s.Refresh(ctx)
}
