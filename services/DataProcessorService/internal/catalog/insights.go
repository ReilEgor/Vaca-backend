package catalog

import (
	"context"
	"fmt"
	"math"
	"time"
)

const (
	leadersShown  = 10
	trendingShown = 10
	// forecastPoints is how many months a straight line needs to say more than "it continues".
	forecastPoints = 3
	// trendWindow is the length of the two periods whose demand is compared.
	trendWindow = 30 * 24 * time.Hour
	monthLayout = "2006-01"
)

// SalaryGrowth is the change of the median salary over the period and its projection.
type SalaryGrowth struct {
	Points []TrendPoint `json:"points"`
	// ChangePercent compares the last month that has a median with the first one; absent with one month.
	ChangePercent *float64  `json:"change_percent"`
	Forecast      *Forecast `json:"forecast"`
}

// Forecast is the median a linear trend gives for the month after the last one.
type Forecast struct {
	Month  string `json:"month"`
	Median int    `json:"median_salary_usd"`
}

// Trend is the demand for a technology in the last 30 days against the 30 days before.
type Trend struct {
	Name     string `json:"name"`
	Current  int64  `json:"current"`
	Previous int64  `json:"previous"`
}

// Insights are the extended reports behind the dashboard cards.
type Insights struct {
	SalaryGrowth SalaryGrowth `json:"salary_growth"`
	Leaders      []Group      `json:"market_leaders"`
	Trending     []Trend      `json:"trending"`
	UpdatedAt    time.Time    `json:"updated_at"`
}

// growth derives the change and the projection from the monthly medians.
func growth(points []TrendPoint) SalaryGrowth {
	g := SalaryGrowth{Points: points}
	var months, medians []float64
	var last time.Time
	for _, p := range points {
		month, err := time.Parse(monthLayout, p.Month)
		if err != nil || p.Median <= 0 {
			continue
		}
		months = append(months, float64(month.Year()*12+int(month.Month())))
		medians = append(medians, float64(p.Median))
		last = month
	}
	n := len(medians)
	if n < 2 {
		return g
	}
	change := math.Round((medians[n-1]/medians[0]-1)*1000) / 10
	g.ChangePercent = &change
	if n < forecastPoints {
		return g
	}
	slope, intercept := line(months, medians)
	next := max(0, int(math.Round(intercept+slope*(months[n-1]+1))))
	g.Forecast = &Forecast{Month: last.AddDate(0, 1, 0).Format(monthLayout), Median: next}
	return g
}

// line fits y = intercept + slope*x by least squares; x must hold at least two different values.
func line(x, y []float64) (slope, intercept float64) {
	var meanX, meanY float64
	for i := range x {
		meanX += x[i] / float64(len(x))
		meanY += y[i] / float64(len(y))
	}
	var covariance, variance float64
	for i := range x {
		covariance += (x[i] - meanX) * (y[i] - meanY)
		variance += (x[i] - meanX) * (x[i] - meanX)
	}
	slope = covariance / variance
	return slope, meanY - slope*meanX
}

// Leaders ranks the companies by the number of their vacancies.
func (s *Store) Leaders(ctx context.Context, f AnalyticsFilter) ([]Group, error) {
	return query[Group](ctx, s, `
		SELECT company, `+medianExpr+`, COUNT(salary), COUNT(*)
		FROM analytics_vacancies WHERE company <> '' AND`+analyticsWhere+`
		GROUP BY company ORDER BY COUNT(*) DESC, company LIMIT $6`, append(f.args(), leadersShown))
}

// Trending compares the demand of the 30 days before the end of the period with the 30 days before them,
// the fastest growing technologies first.
func (s *Store) Trending(ctx context.Context, f AnalyticsFilter) ([]Trend, error) {
	middle := f.To.Add(-trendWindow)
	f.From = middle.Add(-trendWindow)
	return query[Trend](ctx, s, `
		SELECT skill, COUNT(*) FILTER (WHERE created_at >= $6), COUNT(*) FILTER (WHERE created_at < $6)
		FROM analytics_vacancies CROSS JOIN LATERAL unnest(skills) AS skill WHERE`+analyticsWhere+`
		GROUP BY skill
		ORDER BY COUNT(*) FILTER (WHERE created_at >= $6) - COUNT(*) FILTER (WHERE created_at < $6) DESC,
		         COUNT(*) DESC, skill
		LIMIT $7`, append(f.args(), middle, trendingShown))
}

// Insights collects the extended reports for the filter.
func (s *Store) Insights(ctx context.Context, f AnalyticsFilter) (*Insights, error) {
	points, err := s.SalaryTrend(ctx, f)
	if err != nil {
		return nil, err
	}
	result := &Insights{SalaryGrowth: growth(points)}
	if result.Leaders, err = s.Leaders(ctx, f); err != nil {
		return nil, err
	}
	if result.Trending, err = s.Trending(ctx, f); err != nil {
		return nil, err
	}
	rules, err := s.Rules(ctx)
	if err != nil {
		return nil, err
	}
	result.UpdatedAt = rules.RefreshedAt
	return result, nil
}

// SkillsOf ranks the technologies mentioned in the given vacancies, such as the saved ones of a user
// (ТЗ 4.1.7.1). It reads the vacancies themselves: a personal list should not wait for a recalculation.
func (s *Store) SkillsOf(ctx context.Context, ids []int64) ([]SkillCount, error) {
	out, err := query[SkillCount](ctx, s, `
		SELECT skill, COUNT(*)
		FROM vacancies CROSS JOIN LATERAL unnest(skills) AS skill
		WHERE id = ANY ($1) AND status <> 'hidden'
		GROUP BY skill ORDER BY COUNT(*) DESC, skill`, []any{ids})
	if err != nil {
		return nil, fmt.Errorf("skills of vacancies: %w", err)
	}
	return out, nil
}

// SkillCount is how many of the vacancies mention a technology.
type SkillCount struct {
	Name      string `json:"name"`
	Vacancies int64  `json:"vacancies"`
}
