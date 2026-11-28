package catalog

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
)

// SourceInfo describes a source the vacancies come from.
type SourceInfo struct {
	Name      string `json:"name"`
	Vacancies int64  `json:"active_vacancies"`
	// LastRunAt and LastStatus are absent for a source no scraper reads, such as a vacancy added by hand.
	LastRunAt  *time.Time `json:"last_run_at,omitempty"`
	LastStatus *string    `json:"last_status,omitempty"`
}

// Sources lists every source that has vacancies or has been scraped (ТЗ 4.1.3).
func (s *Store) Sources(ctx context.Context) ([]SourceInfo, error) {
	rows, err := s.db.Query(ctx, `
		WITH stored AS (
			SELECT source, COUNT(*) FILTER (WHERE status = 'active') AS active FROM vacancies GROUP BY source
		), last AS (
			SELECT DISTINCT ON (source) source, started_at, status FROM scrape_runs ORDER BY source, started_at DESC
		)
		SELECT COALESCE(stored.source, last.source), COALESCE(stored.active, 0), last.started_at, last.status
		FROM stored FULL JOIN last ON stored.source = last.source
		ORDER BY 1`)
	if err != nil {
		return nil, fmt.Errorf("list sources: %w", err)
	}
	out, err := pgx.CollectRows(rows, pgx.RowToStructByPos[SourceInfo])
	if err != nil {
		return nil, fmt.Errorf("read sources: %w", err)
	}
	return out, nil
}

// sources is open to every signed-in user: the list feeds the search filter.
func (a *api) sources(c *gin.Context) {
	items, err := a.repo.Sources(c.Request.Context())
	respond(c, http.StatusOK, gin.H{"items": items}, err)
}
