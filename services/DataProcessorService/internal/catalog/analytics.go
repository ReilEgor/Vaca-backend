package catalog

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// AnalyticsFilter is the dashboard filter panel: tech stack, experience, location and time period.
type AnalyticsFilter struct {
	Skill      string
	Experience string
	City       string
	From       time.Time
	To         time.Time
}

// Which vacancies and salaries count is decided by the rules inside the analytics_vacancies view.
const analyticsWhere = ` ($1 = '' OR $1 ILIKE ANY (skills))
  AND ($2 = '' OR experience = $2)
  AND ($3 = '' OR city ILIKE $3)
  AND created_at >= $4 AND created_at < $5`

// medianExpr is zero until the group has as many salaries as the rules ask for.
const medianExpr = `CASE WHEN COUNT(salary) >= (SELECT min_sample FROM analytics_rules)
	THEN COALESCE(percentile_cont(0.5) WITHIN GROUP (ORDER BY salary), 0) ELSE 0 END::INT`

func (f AnalyticsFilter) args() []any {
	return []any{escapeLike(f.Skill), f.Experience, escapeLike(f.City), f.From, f.To}
}

// TrendPoint is the median salary of one month.
type TrendPoint struct {
	Month      string `json:"month"`
	Median     int    `json:"median_salary_usd"`
	WithSalary int64  `json:"vacancies_with_salary"`
	Vacancies  int64  `json:"vacancies"`
}

// Group is the statistics of a skill, city or work format.
type Group struct {
	Name       string `json:"name"`
	Median     int    `json:"median_salary_usd"`
	WithSalary int64  `json:"vacancies_with_salary"`
	Vacancies  int64  `json:"vacancies"`
}

func query[T any](ctx context.Context, s *Store, sql string, args []any) ([]T, error) {
	rows, err := s.db.Query(ctx, sql, args...)
	if err != nil {
		return nil, fmt.Errorf("analytics query: %w", err)
	}
	out, err := pgx.CollectRows(rows, pgx.RowToStructByPos[T])
	if err != nil {
		return nil, fmt.Errorf("analytics rows: %w", err)
	}
	return out, nil
}

// SalaryTrend is the monthly median salary.
func (s *Store) SalaryTrend(ctx context.Context, f AnalyticsFilter) ([]TrendPoint, error) {
	return query[TrendPoint](ctx, s, `
		SELECT to_char(date_trunc('month', created_at), 'YYYY-MM') AS month, `+medianExpr+`,
		       COUNT(salary), COUNT(*)
		FROM analytics_vacancies WHERE`+analyticsWhere+`
		GROUP BY 1 ORDER BY 1`, f.args())
}

// Demand ranks the technologies by the number of vacancies that mention them.
func (s *Store) Demand(ctx context.Context, f AnalyticsFilter, limit int) ([]Group, error) {
	return query[Group](ctx, s, `
		SELECT skill, `+medianExpr+`, COUNT(salary), COUNT(*)
		FROM analytics_vacancies CROSS JOIN LATERAL unnest(skills) AS skill WHERE`+analyticsWhere+`
		GROUP BY skill ORDER BY COUNT(*) DESC, skill LIMIT $6`, append(f.args(), limit))
}

// Hubs compares the IT cities.
func (s *Store) Hubs(ctx context.Context, f AnalyticsFilter) ([]Group, error) {
	return query[Group](ctx, s, `
		SELECT city, `+medianExpr+`, COUNT(salary), COUNT(*)
		FROM analytics_vacancies WHERE city <> '' AND`+analyticsWhere+`
		GROUP BY city ORDER BY COUNT(*) DESC, city`, f.args())
}

// Formats compares remote, hybrid and office work.
func (s *Store) Formats(ctx context.Context, f AnalyticsFilter) ([]Group, error) {
	return query[Group](ctx, s, `
		SELECT work_format, `+medianExpr+`, COUNT(salary), COUNT(*)
		FROM analytics_vacancies WHERE work_format <> '' AND`+analyticsWhere+`
		GROUP BY work_format ORDER BY COUNT(*) DESC, work_format`, f.args())
}

// Report is the summary a manager generates for a period.
type Report struct {
	From    time.Time    `json:"from"`
	To      time.Time    `json:"to"`
	Trend   []TrendPoint `json:"salary_trend"`
	Demand  []Group      `json:"demand"`
	Hubs    []Group      `json:"hubs"`
	Formats []Group      `json:"formats"`
}

const reportSkills = 15

// Report collects every section for the filter.
func (s *Store) Report(ctx context.Context, f AnalyticsFilter) (*Report, error) {
	r := &Report{From: f.From, To: f.To}
	var err error
	if r.Trend, err = s.SalaryTrend(ctx, f); err != nil {
		return nil, err
	}
	if r.Demand, err = s.Demand(ctx, f, reportSkills); err != nil {
		return nil, err
	}
	if r.Hubs, err = s.Hubs(ctx, f); err != nil {
		return nil, err
	}
	if r.Formats, err = s.Formats(ctx, f); err != nil {
		return nil, err
	}
	return r, nil
}
