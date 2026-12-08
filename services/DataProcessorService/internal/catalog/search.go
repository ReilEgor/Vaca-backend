package catalog

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
)

// SearchDocument is what the search index knows about a vacancy.
type SearchDocument struct {
	ID           int64
	Title        string
	Company      string
	Location     string
	Description  string
	Requirements string
	About        string
	Skills       []string
}

// Searcher is the full-text search of SearchService (Elasticsearch). It answers which vacancies match a
// query and in what order; the catalog applies the filters, the moderation status and the paging.
type Searcher interface {
	Index(ctx context.Context, documents []SearchDocument) error
	Match(ctx context.Context, query string, limit int) ([]int64, error)
}

// UseSearcher sends the text queries to the search index. Without it, or while the index does not
// answer, the catalog searches with PostgreSQL, so the search keeps working.
func (s *Store) UseSearcher(searcher Searcher) { s.searcher = searcher }

const (
	// indexBatch is how many vacancies go to the index in one request.
	indexBatch = 200
	// syncOverlap repeats the last moments of the previous pass: a change committed late, by a transaction
	// that started before it, is not lost. Indexing a vacancy twice changes nothing.
	syncOverlap = 2 * time.Minute
)

const changedQuery = `
SELECT id, title, company, COALESCE(location, ''), COALESCE(description, ''), COALESCE(requirements, ''),
	COALESCE(about, ''), skills, GREATEST(created_at, COALESCE(updated_at, created_at))
FROM vacancies
WHERE GREATEST(created_at, COALESCE(updated_at, created_at)) > $1
ORDER BY id`

// SyncSearch copies the vacancies to the search index: all of them at the start, then those changed
// since the previous pass. The index keeps a deleted or hidden vacancy, but the catalog never shows it,
// because a search returns identifiers that are checked against the table.
func (s *Store) SyncSearch(ctx context.Context, every time.Duration) {
	if s.searcher == nil {
		return
	}
	var since time.Time
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	for {
		last, count, err := s.indexChanged(ctx, since)
		switch {
		case err != nil:
			slog.Warn("failed to update the search index", slog.Any("error", err))
		case count > 0:
			slog.Info("updated the search index", slog.Int("vacancies", count))
			since = last.Add(-syncOverlap)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// indexChanged sends the vacancies changed after since and returns the latest change it saw.
func (s *Store) indexChanged(ctx context.Context, since time.Time) (time.Time, int, error) {
	rows, err := s.db.Query(ctx, changedQuery, since)
	if err != nil {
		return since, 0, fmt.Errorf("read changed vacancies: %w", err)
	}
	var (
		batch   []SearchDocument
		d       SearchDocument
		changed time.Time
		last    = since
	)
	_, err = pgx.ForEachRow(rows, []any{
		&d.ID, &d.Title, &d.Company, &d.Location, &d.Description, &d.Requirements, &d.About, &d.Skills, &changed,
	}, func() error {
		batch = append(batch, d)
		if changed.After(last) {
			last = changed
		}
		return nil
	})
	if err != nil {
		return since, 0, fmt.Errorf("read changed vacancies: %w", err)
	}
	for start := 0; start < len(batch); start += indexBatch {
		if err = s.searcher.Index(ctx, batch[start:min(start+indexBatch, len(batch))]); err != nil {
			return since, 0, fmt.Errorf("index vacancies: %w", err)
		}
	}
	return last, len(batch), nil
}

// matchQuery asks the index for the vacancies that match the text. ok is false when the index cannot
// answer and the search has to fall back to PostgreSQL.
func (s *Store) matchQuery(ctx context.Context, query string) (ids []int64, ok bool) {
	if s.searcher == nil || query == "" {
		return nil, false
	}
	ids, err := s.searcher.Match(ctx, query, maxRanked)
	if err != nil {
		slog.Warn("the search index did not answer, searching with PostgreSQL", slog.Any("error", err))
		return nil, false
	}
	if ids == nil {
		ids = []int64{}
	}
	return ids, true
}
