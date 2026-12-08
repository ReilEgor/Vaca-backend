package catalog

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/ReilEgor/Vaca/authkit"
	"github.com/ReilEgor/Vaca/authkit/ginauth"
	"github.com/gin-gonic/gin"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	outPkg "github.com/ReilEgor/Vaca/pkg"
)

const (
	maxPageSize   = 100
	defaultPage   = 20
	defaultTop    = 15
	defaultMonths = 6
	maxKeywords   = 100
)

// Reader and Writer are what the handlers need from the store.
type Reader interface {
	Sources(ctx context.Context) ([]SourceInfo, error)
	Get(ctx context.Context, id int64, includeHidden bool) (*Item, error)
	Search(ctx context.Context, f Filter) ([]Item, int64, error)
	History(ctx context.Context, id int64) ([]Change, error)
	Stats(ctx context.Context) ([]SourceStats, error)
	Runs(ctx context.Context, source string, from, to time.Time) ([]outPkg.ScrapeRun, error)
	SalaryTrend(ctx context.Context, f AnalyticsFilter) ([]TrendPoint, error)
	Demand(ctx context.Context, f AnalyticsFilter, limit int) ([]Group, error)
	Hubs(ctx context.Context, f AnalyticsFilter) ([]Group, error)
	Formats(ctx context.Context, f AnalyticsFilter) ([]Group, error)
	Report(ctx context.Context, f AnalyticsFilter) (*Report, error)
}

// Writer is the moderation side of the store.
type Writer interface {
	Create(ctx context.Context, v Vacancy, category string) (int64, error)
	Update(ctx context.Context, id int64, e Edit, actor string) error
	Delete(ctx context.Context, id int64) error
	ArchiveStale(ctx context.Context, before time.Time) (int64, error)
}

// Repository is the whole store.
type Repository interface {
	Reader
	Writer
	Statistics
}

type api struct {
	repo  Repository
	tasks Dispatcher
	rates Rates
	now   func() time.Time
}

// NewHandler serves the catalog and analytics API. Reading is public for analytics; vacancies need
// a signed-in user; moderation and starting the scrapers need a manager, archiving an admin.
// Staff changes are handed to audit, which may be nil.
func NewHandler(
	repo Repository, tasks Dispatcher, rates Rates, verifier authkit.Verifier, audit ginauth.Recorder,
) http.Handler {
	a := &api{repo: repo, tasks: tasks, rates: rates, now: time.Now}
	r := gin.New()
	r.Use(gin.Recovery(), ginauth.Audit(audit))
	r.GET("/metrics", gin.WrapH(promhttp.Handler()))
	r.GET("/health", func(c *gin.Context) { c.JSON(http.StatusOK, gin.H{"status": "ok"}) })

	analytics := r.Group("/api/v1/analytics")
	analytics.GET("/salary-trend", a.salaryTrend)
	analytics.GET("/demand", a.demand)
	analytics.GET("/hubs", a.hubs)
	analytics.GET("/formats", a.formats)
	analytics.GET("/report", ginauth.Authenticate(verifier), ginauth.RequireRole(authkit.RoleManager), a.report)
	a.insightRoutes(analytics, verifier)

	cat := r.Group("/api/v1/catalog", ginauth.Authenticate(verifier))
	cat.GET("/vacancies", a.search)
	cat.GET("/vacancies/:id", a.get)
	cat.GET("/sources", a.sources)

	manager := cat.Group("", ginauth.RequireRole(authkit.RoleManager))
	manager.POST("/vacancies", a.create)
	manager.PATCH("/vacancies/:id", a.update)
	manager.DELETE("/vacancies/:id", a.remove)
	manager.GET("/vacancies/:id/history", a.history)
	manager.GET("/stats", a.stats)
	manager.GET("/runs", a.runs)
	manager.POST("/runs", a.startRun)

	cat.POST("/archive", ginauth.RequireRole(authkit.RoleAdmin), a.archive)
	return r
}

func fail(c *gin.Context, status int, msg string) {
	c.AbortWithStatusJSON(status, gin.H{"error": msg})
}

func respond(c *gin.Context, status int, value any, err error) {
	switch {
	case err == nil && value == nil:
		c.Status(status)
	case err == nil:
		c.JSON(status, value)
	case errors.Is(err, ErrNotFound):
		fail(c, http.StatusNotFound, "not found")
	case errors.Is(err, ErrInvalidInput):
		fail(c, http.StatusBadRequest, err.Error())
	case errors.Is(err, ErrConflict):
		fail(c, http.StatusConflict, ErrConflict.Error())
	default:
		slog.Error("request failed", slog.String("path", c.FullPath()), slog.Any("error", err))
		fail(c, http.StatusInternalServerError, "internal error")
	}
}

func intQuery(c *gin.Context, key string, fallback int) int {
	n, err := strconv.Atoi(c.Query(key))
	if err != nil {
		return fallback
	}
	return n
}

func idParam(c *gin.Context) (int64, bool) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		fail(c, http.StatusBadRequest, "invalid id")
		return 0, false
	}
	return id, true
}

func isManager(c *gin.Context) bool {
	return ginauth.Claims(c).Role.Rank() >= authkit.RoleManager.Rank()
}

// maxProfileText bounds the profile fields taken from a request.
const maxProfileText = 500

// candidate reads the profile the client sends with the my_* parameters.
func candidate(c *gin.Context) Candidate {
	text := func(key string) string { return truncate(c.Query(key), maxProfileText) }
	return NewCandidate(text("my_stack"), text("my_level"), text("my_city"), intQuery(c, "my_salary", 0)).
		Prefer(text("my_format"))
}

func (a *api) search(c *gin.Context) {
	limit := intQuery(c, "limit", defaultPage)
	if limit <= 0 {
		limit = defaultPage
	}
	f := Filter{
		Query: c.Query("query"), Location: c.Query("location"), Source: c.Query("source"),
		Experience: c.Query("experience"), WorkFormat: c.Query("work_format"), Skill: CanonicalSkill(c.Query("skill")),
		Status: "active", Limit: min(limit, maxPageSize), Offset: max(intQuery(c, "offset", 0), 0),
		Candidate: candidate(c), ByMatch: c.Query("sort") == "match",
	}
	// Only moderators may look at archived or hidden vacancies.
	if status := c.Query("status"); status != "" && isManager(c) {
		f.Status = status
	}
	items, total, err := a.repo.Search(c.Request.Context(), f)
	respond(c, http.StatusOK, gin.H{"items": items, "total": total}, err)
}

func (a *api) get(c *gin.Context) {
	if id, ok := idParam(c); ok {
		item, err := a.repo.Get(c.Request.Context(), id, isManager(c))
		if err == nil {
			if me := candidate(c); !me.Empty() {
				m := me.Score(*item)
				item.Match = &m
			}
		}
		respond(c, http.StatusOK, item, err)
	}
}

type createRequest struct {
	Title       string `json:"title"`
	Company     string `json:"company"`
	Location    string `json:"location"`
	Salary      string `json:"salary"`
	Description string `json:"description"`
	Link        string `json:"link"`
	Category    string `json:"category"`
}

func (a *api) create(c *gin.Context) {
	var req createRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		fail(c, http.StatusBadRequest, "invalid request body")
		return
	}
	v, ok := Normalize(outPkg.Vacancy{
		Title: req.Title, Company: req.Company, Location: req.Location, Salary: req.Salary,
		Description: req.Description, Link: req.Link,
	}, a.rates)
	if !ok || v.Source == "" {
		fail(c, http.StatusBadRequest, "a title and an absolute link are required")
		return
	}
	id, err := a.repo.Create(c.Request.Context(), v, req.Category)
	respond(c, http.StatusCreated, gin.H{"id": id}, err)
}

func (a *api) update(c *gin.Context) {
	id, ok := idParam(c)
	if !ok {
		return
	}
	var e Edit
	if err := c.ShouldBindJSON(&e); err != nil {
		fail(c, http.StatusBadRequest, "invalid request body")
		return
	}
	if err := validateEdit(e); err != nil {
		respond(c, http.StatusNoContent, nil, err)
		return
	}
	respond(c, http.StatusNoContent, nil, a.repo.Update(c.Request.Context(), id, e, ginauth.Claims(c).Subject))
}

func validateEdit(e Edit) error {
	if e.Title != nil && *e.Title == "" {
		return fmt.Errorf("%w: the title cannot be empty", ErrInvalidInput)
	}
	if e.Status != nil && !slices.Contains([]string{"active", "archived", "hidden"}, *e.Status) {
		return fmt.Errorf("%w: status must be active, archived or hidden", ErrInvalidInput)
	}
	return nil
}

func (a *api) remove(c *gin.Context) {
	if id, ok := idParam(c); ok {
		respond(c, http.StatusNoContent, nil, a.repo.Delete(c.Request.Context(), id))
	}
}

func (a *api) history(c *gin.Context) {
	if id, ok := idParam(c); ok {
		changes, err := a.repo.History(c.Request.Context(), id)
		respond(c, http.StatusOK, gin.H{"items": changes}, err)
	}
}

func (a *api) stats(c *gin.Context) {
	stats, err := a.repo.Stats(c.Request.Context())
	respond(c, http.StatusOK, gin.H{"items": stats}, err)
}

// runs is the scraper journal of a period (ТЗ 4.1.3.2).
func (a *api) runs(c *gin.Context) {
	if f, ok := a.filter(c); ok {
		items, err := a.repo.Runs(c.Request.Context(), c.Query("source"), f.From, f.To)
		respond(c, http.StatusOK, gin.H{"items": items}, err)
	}
}

// startRun queues a scrape; its outcome appears in the journal under the returned task.
func (a *api) startRun(c *gin.Context) {
	var req struct {
		Keywords string `json:"keywords"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || utf8.RuneCountInString(req.Keywords) > maxKeywords {
		fail(c, http.StatusBadRequest, "keywords must be a string of at most 100 characters")
		return
	}
	id, err := a.tasks.Dispatch(c.Request.Context(), strings.Fields(req.Keywords))
	respond(c, http.StatusAccepted, gin.H{"task_id": id}, err)
}

func (a *api) archive(c *gin.Context) {
	var req struct {
		OlderThanDays int `json:"older_than_days"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || req.OlderThanDays < 1 {
		fail(c, http.StatusBadRequest, "older_than_days must be at least 1")
		return
	}
	n, err := a.repo.ArchiveStale(c.Request.Context(), a.now().AddDate(0, 0, -req.OlderThanDays))
	respond(c, http.StatusOK, gin.H{"archived": n}, err)
}

// filter reads the dashboard filters; the period is "from"/"to" dates or the last "months" months.
func (a *api) filter(c *gin.Context) (AnalyticsFilter, bool) {
	now := a.now()
	f := AnalyticsFilter{
		Skill: CanonicalSkill(c.Query("skill")), Experience: c.Query("experience"), City: c.Query("location"),
		From: now.AddDate(0, -max(intQuery(c, "months", defaultMonths), 1), 0), To: now.AddDate(0, 0, 1),
	}
	for key, target := range map[string]*time.Time{"from": &f.From, "to": &f.To} {
		raw := c.Query(key)
		if raw == "" {
			continue
		}
		day, err := time.Parse(time.DateOnly, raw)
		if err != nil {
			fail(c, http.StatusBadRequest, key+" must be a date YYYY-MM-DD")
			return f, false
		}
		if key == "to" {
			day = day.AddDate(0, 0, 1) // the end date is inclusive
		}
		*target = day
	}
	if !f.From.Before(f.To) {
		fail(c, http.StatusBadRequest, "the period is empty")
		return f, false
	}
	return f, true
}

func section[T any](c *gin.Context, a *api, load func(context.Context, AnalyticsFilter) ([]T, error)) {
	if f, ok := a.filter(c); ok {
		items, err := load(c.Request.Context(), f)
		respond(c, http.StatusOK, gin.H{"items": items}, err)
	}
}

func (a *api) salaryTrend(c *gin.Context) { section(c, a, a.repo.SalaryTrend) }
func (a *api) hubs(c *gin.Context)        { section(c, a, a.repo.Hubs) }
func (a *api) formats(c *gin.Context)     { section(c, a, a.repo.Formats) }

func (a *api) demand(c *gin.Context) {
	limit := min(max(intQuery(c, "limit", defaultTop), 1), maxPageSize)
	section(c, a, func(ctx context.Context, f AnalyticsFilter) ([]Group, error) {
		return a.repo.Demand(ctx, f, limit)
	})
}

func (a *api) report(c *gin.Context) {
	if f, ok := a.filter(c); ok {
		r, err := a.repo.Report(c.Request.Context(), f)
		respond(c, http.StatusOK, r, err)
	}
}
