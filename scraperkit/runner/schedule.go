package runner

import (
	"context"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"

	outPkg "github.com/ReilEgor/Vaca/pkg"
)

// ParseQueries splits "golang, java" into one search per entry. An empty list means one search
// without keywords, which reads the newest offers.
func ParseQueries(raw string) [][]string {
	var queries [][]string
	for _, part := range strings.Split(raw, ",") {
		if words := strings.Fields(part); len(words) > 0 {
			queries = append(queries, words)
		}
	}
	if len(queries) == 0 {
		return [][]string{{}}
	}
	return queries
}

// Schedule runs the searches at once and then every interval until the context is canceled.
// A non-positive interval turns the schedule off.
func (r *Runner) Schedule(ctx context.Context, interval time.Duration, queries [][]string) {
	if interval <= 0 {
		return
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		for _, query := range queries {
			if ctx.Err() != nil {
				return
			}
			task := outPkg.ScrapeTask{ID: uuid.New(), Keyword: query, Source: r.source}
			if err := r.Execute(ctx, task); err != nil {
				r.logger.Error("scheduled run failed", slog.Any("keywords", query), slog.Any("error", err))
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
