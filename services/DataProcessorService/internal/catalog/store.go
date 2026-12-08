package catalog

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/ReilEgor/Vaca/dbkit"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	outPkg "github.com/ReilEgor/Vaca/pkg"
)

//go:embed migrations/*.up.sql
var migrationFiles embed.FS

// Schema is the migration set of the vacancy tables.
var Schema = dbkit.Schema{Files: migrationFiles, Table: "catalog_schema_migrations", LockKey: 7_245_004}

// Errors of the catalog.
var (
	ErrNotFound     = errors.New("not found")
	ErrInvalidInput = errors.New("invalid input")
	ErrConflict     = errors.New("a vacancy with this link already exists")
)

// Item is a stored vacancy as returned by the API.
type Item struct {
	ID           int64     `json:"id"`
	Title        string    `json:"title"`
	Company      string    `json:"company"`
	Location     string    `json:"location"`
	Salary       string    `json:"salary"`
	SalaryMin    int       `json:"salary_min_usd,omitempty"`
	SalaryMax    int       `json:"salary_max_usd,omitempty"`
	Description  string    `json:"description,omitempty"`
	Requirements string    `json:"requirements,omitempty"`
	About        string    `json:"about,omitempty"`
	Link         string    `json:"link"`
	Source       string    `json:"source"`
	Experience   string    `json:"experience"`
	WorkFormat   string    `json:"work_format"`
	Skills       []string  `json:"skills"`
	Category     string    `json:"category"`
	Status       string    `json:"status"`
	CreatedAt    time.Time `json:"created_at"`
	LastSeenAt   time.Time `json:"last_seen_at"`
	// Match is set when the request tells what the user is looking for.
	Match *Match `json:"match,omitempty"`
}

// Filter narrows a search; empty fields match everything.
type Filter struct {
	Query      string
	Location   string
	Source     string
	Experience string
	WorkFormat string
	Skill      string
	Status     string
	Limit      int
	Offset     int

	// Candidate is the profile of the user; ByMatch orders the results by how well they suit it.
	Candidate Candidate
	ByMatch   bool
}

// Store keeps the vacancies in PostgreSQL.
type Store struct {
	db       *pgxpool.Pool
	rates    Rates
	searcher Searcher
}

// NewStore builds the store.
func NewStore(db *pgxpool.Pool, rates Rates) *Store { return &Store{db: db, rates: rates} }

const findDuplicateQuery = `
SELECT id, title, company, location, salary, description, requirements, status, url
FROM vacancies
WHERE url = $1 OR ($2 <> '' AND dedup_hash = $2)
ORDER BY (url = $1) DESC, id
LIMIT 1`

const insertQuery = `
INSERT INTO vacancies (title, company, location, salary, description, url, requirements, about, task_id,
	source, city, salary_min, salary_max, experience, work_format, skills, dedup_hash, category, status)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, 'active')
ON CONFLICT (url) DO NOTHING
RETURNING id`

// SaveBatch normalizes and deduplicates the scraped vacancies. A known offer is refreshed, and its
// previous values are kept in the history when something changed.
func (s *Store) SaveBatch(ctx context.Context, result outPkg.ScrapeResult) error {
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		for _, raw := range result.Vacancies {
			v, ok := Normalize(raw, s.rates)
			if !ok {
				continue
			}
			if err := s.upsert(ctx, tx, v, result.TaskID.String()); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("save batch: %w", err)
	}
	return nil
}

func (s *Store) upsert(ctx context.Context, tx pgx.Tx, v Vacancy, taskID string) error {
	var (
		id                                                        int64
		title, company, location, salary, desc, reqs, status, url string
	)
	err := tx.QueryRow(ctx, findDuplicateQuery, v.URL, v.DedupHash).
		Scan(&id, &title, &company, &location, &salary, &desc, &reqs, &status, &url)
	if errors.Is(err, pgx.ErrNoRows) {
		err = tx.QueryRow(ctx, insertQuery, v.Title, v.Company, v.Location, v.SalaryText, v.Description, v.URL,
			v.Requirements, v.About, taskID, v.Source, v.City, v.Salary.Min, v.Salary.Max, v.Experience,
			v.WorkFormat, v.Skills, v.DedupHash, "").Scan(&id)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("insert vacancy: %w", err)
		}
		return nil
	}
	if err != nil {
		return fmt.Errorf("find duplicate: %w", err)
	}

	// A copy of the offer under another link only confirms that it is still open.
	if url != v.URL {
		return touch(ctx, tx, id)
	}
	changed := title != v.Title || company != v.Company || location != v.Location || salary != v.SalaryText ||
		desc != v.Description || reqs != v.Requirements
	return refresh(ctx, tx, id, v, changed)
}

// touch records that the offer is still published; an archived one becomes active again.
func touch(ctx context.Context, tx pgx.Tx, id int64) error {
	_, err := tx.Exec(ctx, `UPDATE vacancies SET last_seen_at = NOW(),
		status = CASE WHEN status = 'archived' THEN 'active' ELSE status END WHERE id = $1`, id)
	if err != nil {
		return fmt.Errorf("touch vacancy: %w", err)
	}
	return nil
}

// refresh applies a changed scrape. Manual corrections win over the scraper.
func refresh(ctx context.Context, tx pgx.Tx, id int64, v Vacancy, changed bool) error {
	var edited bool
	if err := tx.QueryRow(ctx, `SELECT manually_edited FROM vacancies WHERE id = $1`, id).Scan(&edited); err != nil {
		return fmt.Errorf("read edit flag: %w", err)
	}
	if !changed || edited {
		return touch(ctx, tx, id)
	}
	if err := addHistory(ctx, tx, id, "scraper"); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `
		UPDATE vacancies SET title = $2, company = $3, location = $4, salary = $5, description = $6,
			requirements = $7, about = $8, city = $9, salary_min = $10, salary_max = $11, experience = $12,
			work_format = $13, skills = $14, dedup_hash = $15, last_seen_at = NOW(), updated_at = NOW(),
			status = CASE WHEN status = 'archived' THEN 'active' ELSE status END
		WHERE id = $1`,
		id, v.Title, v.Company, v.Location, v.SalaryText, v.Description, v.Requirements, v.About, v.City,
		v.Salary.Min, v.Salary.Max, v.Experience, v.WorkFormat, v.Skills, v.DedupHash)
	if err != nil {
		return fmt.Errorf("update vacancy: %w", err)
	}
	return nil
}

// addHistory keeps a snapshot of the row before it changes.
func addHistory(ctx context.Context, tx pgx.Tx, id int64, actor string) error {
	_, err := tx.Exec(ctx, `
		INSERT INTO vacancy_history (vacancy_id, actor, snapshot)
		SELECT id, $2, jsonb_build_object('title', title, 'company', company, 'location', location,
			'salary', salary, 'description', description, 'requirements', requirements, 'skills', skills,
			'category', category, 'status', status)
		FROM vacancies WHERE id = $1`, id, actor)
	if err != nil {
		return fmt.Errorf("add history: %w", err)
	}
	return nil
}

const itemColumns = `id, title, company, COALESCE(location, ''), COALESCE(salary, ''), salary_min, salary_max,
	COALESCE(description, ''), COALESCE(requirements, ''), COALESCE(about, ''), url, source, experience,
	work_format, skills, category, status, created_at, last_seen_at`

func scanItem(row pgx.Row, extra ...any) (Item, error) {
	var i Item
	dest := []any{
		&i.ID, &i.Title, &i.Company, &i.Location, &i.Salary, &i.SalaryMin, &i.SalaryMax, &i.Description,
		&i.Requirements, &i.About, &i.Link, &i.Source, &i.Experience, &i.WorkFormat, &i.Skills, &i.Category,
		&i.Status, &i.CreatedAt, &i.LastSeenAt,
	}
	if err := row.Scan(append(dest, extra...)...); err != nil {
		return i, fmt.Errorf("scan vacancy: %w", err)
	}
	return i, nil
}

// Get returns one vacancy; hidden ones are returned only when includeHidden is set.
func (s *Store) Get(ctx context.Context, id int64, includeHidden bool) (*Item, error) {
	i, err := scanItem(s.db.QueryRow(ctx,
		`SELECT `+itemColumns+` FROM vacancies WHERE id = $1 AND (status <> 'hidden' OR $2)`, id, includeHidden))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &i, nil
}

// filterWhere applies the filters; $1 is the text query, matched by one of the two searches below.
const filterWhere = `
  AND ($2 = '' OR location ILIKE '%' || $2 || '%' OR city ILIKE $2)
  AND ($3 = '' OR source = $3)
  AND ($4 = '' OR experience = $4)
  AND ($5 = '' OR work_format = $5)
  AND ($6 = '' OR $6 ILIKE ANY (skills))
  AND status = $7`

// The text search of PostgreSQL: the fallback when the search index does not answer. Results are ranked
// by relevance (title matches weigh more) and then by freshness.
const (
	textWhere = `
WHERE ($1 = '' OR search_vector @@ websearch_to_tsquery('simple', $1))` + filterWhere
	textOrder = `
ORDER BY CASE WHEN $1 = '' THEN 0 ELSE ts_rank(search_vector, websearch_to_tsquery('simple', $1)) END DESC,
         created_at DESC, id DESC`
)

// The search of Elasticsearch: $1 is the list of the matching vacancies, the most relevant first.
const (
	indexWhere = `
WHERE id = ANY ($1::bigint[])` + filterWhere
	indexOrder = `
ORDER BY array_position($1::bigint[], id)`
)

const pageTail = `
LIMIT $8 OFFSET $9`

// maxRanked bounds how many of the matching vacancies are compared with a profile.
const maxRanked = 5000

const rankColumns = `SELECT id, COALESCE(location, ''), salary_min, salary_max, experience, work_format, skills,
COUNT(*) OVER () FROM vacancies`

// plan picks the search: the index when there is a text query and it answers, PostgreSQL otherwise.
// It returns the condition, the order and the first argument of the query.
func (s *Store) plan(ctx context.Context, f Filter) (where, order string, text any) {
	if ids, ok := s.matchQuery(ctx, f.Query); ok {
		return indexWhere, indexOrder, ids
	}
	return textWhere, textOrder, f.Query
}

// Search returns a page of vacancies and the number of matches.
func (s *Store) Search(ctx context.Context, f Filter) ([]Item, int64, error) {
	where, order, text := s.plan(ctx, f)
	if f.ByMatch && !f.Candidate.Empty() {
		return s.ranked(ctx, f, where, order, text)
	}
	query := `SELECT ` + itemColumns + `, COUNT(*) OVER () FROM vacancies` + where + order + pageTail
	rows, err := s.db.Query(ctx, query, text, escapeLike(f.Location), f.Source, f.Experience,
		f.WorkFormat, escapeLike(f.Skill), f.Status, f.Limit, f.Offset)
	if err != nil {
		return nil, 0, fmt.Errorf("search: %w", err)
	}
	defer rows.Close()
	out := []Item{}
	var total int64
	for rows.Next() {
		i, scanErr := scanItem(rows, &total)
		if scanErr != nil {
			return nil, 0, scanErr
		}
		// The list view does not need the long texts.
		i.Description, i.About = "", ""
		out = append(out, i)
	}
	if err = rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("read search: %w", err)
	}
	f.Candidate.annotate(out)
	return out, total, nil
}

// ranked compares every matching vacancy with the profile and returns the requested page of the best.
// Equal matches keep the order of an ordinary search; vacancies without a percent close the list.
func (s *Store) ranked(ctx context.Context, f Filter, where, order string, text any) ([]Item, int64, error) {
	rows, err := s.db.Query(ctx, rankColumns+where+order+`
LIMIT $8`, text, escapeLike(f.Location), f.Source, f.Experience, f.WorkFormat, escapeLike(f.Skill), f.Status,
		maxRanked)
	if err != nil {
		return nil, 0, fmt.Errorf("rank: %w", err)
	}
	type scored struct {
		id      int64
		percent int
	}
	var (
		all   []scored
		total int64
		v     Item
	)
	_, err = pgx.ForEachRow(rows, []any{
		&v.ID, &v.Location, &v.SalaryMin, &v.SalaryMax, &v.Experience, &v.WorkFormat, &v.Skills, &total,
	}, func() error {
		all = append(all, scored{id: v.ID, percent: f.Candidate.Score(v).rank()})
		return nil
	})
	if err != nil {
		return nil, 0, fmt.Errorf("read ranking: %w", err)
	}
	slices.SortStableFunc(all, func(a, b scored) int { return b.percent - a.percent })
	if f.Offset >= len(all) {
		return []Item{}, min(total, maxRanked), nil
	}
	all = all[f.Offset:min(f.Offset+f.Limit, len(all))]
	ids := make([]int64, len(all))
	for i, a := range all {
		ids[i] = a.id
	}

	page, err := s.db.Query(ctx, `SELECT `+itemColumns+` FROM vacancies WHERE id = ANY ($1)
		ORDER BY array_position($1, id)`, ids)
	if err != nil {
		return nil, 0, fmt.Errorf("read ranked page: %w", err)
	}
	defer page.Close()
	out := []Item{}
	for page.Next() {
		i, scanErr := scanItem(page)
		if scanErr != nil {
			return nil, 0, scanErr
		}
		i.Description, i.About = "", ""
		out = append(out, i)
	}
	if err = page.Err(); err != nil {
		return nil, 0, fmt.Errorf("read ranked page: %w", err)
	}
	f.Candidate.annotate(out)
	return out, min(total, maxRanked), nil
}

func escapeLike(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}

// Retag brings the stored technologies up to date with the dictionary and returns how many vacancies
// changed. A scrape recalculates them only when the text of an offer changes. Manual corrections stay.
func (s *Store) Retag(ctx context.Context) (int, error) {
	rows, err := s.db.Query(ctx, `SELECT id, title, COALESCE(requirements, ''), COALESCE(description, ''), skills
		FROM vacancies WHERE NOT manually_edited`)
	if err != nil {
		return 0, fmt.Errorf("retag: %w", err)
	}
	var (
		id                               int64
		title, requirements, description string
		stored                           []string
		batch                            pgx.Batch
	)
	_, err = pgx.ForEachRow(rows, []any{&id, &title, &requirements, &description, &stored}, func() error {
		if found := vacancySkills(title, requirements, description); !slices.Equal(found, stored) {
			batch.Queue(`UPDATE vacancies SET skills = $2, updated_at = NOW() WHERE id = $1 AND NOT manually_edited`,
				id, found)
		}
		return nil
	})
	if err != nil {
		return 0, fmt.Errorf("read vacancies to retag: %w", err)
	}
	if batch.Len() == 0 {
		return 0, nil
	}
	if err = s.db.SendBatch(ctx, &batch).Close(); err != nil {
		return 0, fmt.Errorf("retag vacancies: %w", err)
	}
	return batch.Len(), nil
}

// Edit is a manual correction; nil fields stay unchanged.
type Edit struct {
	Title       *string   `json:"title"`
	Company     *string   `json:"company"`
	Location    *string   `json:"location"`
	Salary      *string   `json:"salary"`
	Description *string   `json:"description"`
	Skills      *[]string `json:"skills"`
	Category    *string   `json:"category"`
	Status      *string   `json:"status"`
}

// Create adds a vacancy by hand.
func (s *Store) Create(ctx context.Context, v Vacancy, category string) (int64, error) {
	var id int64
	err := s.db.QueryRow(ctx, insertQuery, v.Title, v.Company, v.Location, v.SalaryText, v.Description, v.URL,
		v.Requirements, v.About, "00000000-0000-0000-0000-000000000000", v.Source, v.City, v.Salary.Min,
		v.Salary.Max, v.Experience, v.WorkFormat, v.Skills, v.DedupHash, category).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, ErrConflict
	}
	if err != nil {
		return 0, fmt.Errorf("create vacancy: %w", err)
	}
	return id, nil
}

// Update applies a manual correction and records the previous version.
func (s *Store) Update(ctx context.Context, id int64, e Edit, actor string) error {
	var salaryMin, salaryMax *int
	var city *string
	if e.Salary != nil {
		parsed := ParseSalary(*e.Salary, s.rates)
		salaryMin, salaryMax = &parsed.Min, &parsed.Max
	}
	if e.Location != nil {
		c := City(*e.Location)
		city = &c
	}
	var skills []string
	if e.Skills != nil {
		skills = append([]string{}, *e.Skills...)
	}
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if err := addHistory(ctx, tx, id, actor); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `
			UPDATE vacancies SET title = COALESCE($2, title), company = COALESCE($3, company),
				location = COALESCE($4, location), salary = COALESCE($5, salary),
				description = COALESCE($6, description), skills = COALESCE($7, skills),
				category = COALESCE($8, category), status = COALESCE($9, status),
				salary_min = COALESCE($10, salary_min), salary_max = COALESCE($11, salary_max),
				city = COALESCE($12, city), manually_edited = TRUE, updated_at = NOW()
			WHERE id = $1`,
			id, e.Title, e.Company, e.Location, e.Salary, e.Description, skills, e.Category, e.Status,
			salaryMin, salaryMax, city)
		if err != nil {
			return fmt.Errorf("update: %w", err)
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("update vacancy: %w", err)
	}
	return nil
}

// Delete removes a vacancy together with its history.
func (s *Store) Delete(ctx context.Context, id int64) error {
	tag, err := s.db.Exec(ctx, `DELETE FROM vacancies WHERE id = $1`, id)
	if err != nil {
		return fmt.Errorf("delete vacancy: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// Change is one entry of the history of a vacancy: the values before the change.
type Change struct {
	Actor     string         `json:"actor"`
	ChangedAt time.Time      `json:"changed_at"`
	Previous  map[string]any `json:"previous"`
}

// History returns the changes of a vacancy, newest first.
func (s *Store) History(ctx context.Context, id int64) ([]Change, error) {
	rows, err := s.db.Query(ctx, `SELECT actor, changed_at, snapshot FROM vacancy_history
		WHERE vacancy_id = $1 ORDER BY changed_at DESC, id DESC LIMIT 100`, id)
	if err != nil {
		return nil, fmt.Errorf("history: %w", err)
	}
	defer rows.Close()
	out := []Change{}
	for rows.Next() {
		var c Change
		var raw []byte
		if err = rows.Scan(&c.Actor, &c.ChangedAt, &raw); err != nil {
			return nil, fmt.Errorf("scan history: %w", err)
		}
		if err = json.Unmarshal(raw, &c.Previous); err != nil {
			return nil, fmt.Errorf("decode history: %w", err)
		}
		out = append(out, c)
	}
	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("read history: %w", err)
	}
	return out, nil
}

// ArchiveStale archives active vacancies the scrapers have not seen since the moment.
func (s *Store) ArchiveStale(ctx context.Context, before time.Time) (int64, error) {
	tag, err := s.db.Exec(ctx,
		`UPDATE vacancies SET status = 'archived', updated_at = NOW() WHERE status = 'active' AND last_seen_at < $1`,
		before)
	if err != nil {
		return 0, fmt.Errorf("archive: %w", err)
	}
	return tag.RowsAffected(), nil
}

// SourceStats counts the vacancies of one source.
type SourceStats struct {
	Source   string `json:"source"`
	Total    int64  `json:"total"`
	Active   int64  `json:"active"`
	Archived int64  `json:"archived"`
	LastWeek int64  `json:"added_last_7_days"`
}

// Stats returns the counts per source (ТЗ 4.1.3, 4.1.4).
func (s *Store) Stats(ctx context.Context) ([]SourceStats, error) {
	rows, err := s.db.Query(ctx, `
		SELECT source, COUNT(*), COUNT(*) FILTER (WHERE status = 'active'),
		       COUNT(*) FILTER (WHERE status = 'archived'),
		       COUNT(*) FILTER (WHERE created_at > NOW() - INTERVAL '7 days')
		FROM vacancies GROUP BY source ORDER BY COUNT(*) DESC, source`)
	if err != nil {
		return nil, fmt.Errorf("stats: %w", err)
	}
	out, err := pgx.CollectRows(rows, pgx.RowToStructByPos[SourceStats])
	if err != nil {
		return nil, fmt.Errorf("read stats: %w", err)
	}
	return out, nil
}
