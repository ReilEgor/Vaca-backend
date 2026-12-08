package catalog

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/ReilEgor/Vaca/authkit"
	"github.com/ReilEgor/Vaca/authkit/mocks"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"

	outPkg "github.com/ReilEgor/Vaca/pkg"
)

type fakeRepo struct {
	err      error
	filter   *Filter
	keywords *[]string
}

func (f fakeRepo) Get(context.Context, int64, bool) (*Item, error) { return &Item{}, f.err }
func (f fakeRepo) Search(_ context.Context, q Filter) ([]Item, int64, error) {
	if f.filter != nil {
		*f.filter = q
	}
	return []Item{}, 0, f.err
}
func (f fakeRepo) History(context.Context, int64) ([]Change, error) { return nil, f.err }
func (f fakeRepo) Stats(context.Context) ([]SourceStats, error)     { return nil, f.err }
func (f fakeRepo) SalaryTrend(context.Context, AnalyticsFilter) ([]TrendPoint, error) {
	return nil, f.err
}
func (f fakeRepo) Demand(context.Context, AnalyticsFilter, int) ([]Group, error) { return nil, f.err }
func (f fakeRepo) Hubs(context.Context, AnalyticsFilter) ([]Group, error)        { return nil, f.err }
func (f fakeRepo) Formats(context.Context, AnalyticsFilter) ([]Group, error)     { return nil, f.err }
func (f fakeRepo) Report(context.Context, AnalyticsFilter) (*Report, error)      { return &Report{}, f.err }
func (f fakeRepo) Insights(context.Context, AnalyticsFilter) (*Insights, error) {
	return &Insights{}, f.err
}
func (f fakeRepo) SkillsOf(context.Context, []int64) ([]SkillCount, error) { return nil, f.err }
func (f fakeRepo) Rules(context.Context) (*Rules, error)                   { return &Rules{}, f.err }
func (f fakeRepo) SaveRules(context.Context, Rules) error                  { return f.err }
func (f fakeRepo) Refresh(context.Context) error                           { return f.err }
func (f fakeRepo) Sources(context.Context) ([]SourceInfo, error)           { return nil, f.err }
func (f fakeRepo) Runs(context.Context, string, time.Time, time.Time) ([]outPkg.ScrapeRun, error) {
	return nil, f.err
}
func (f fakeRepo) Create(context.Context, Vacancy, string) (int64, error) { return 1, f.err }
func (f fakeRepo) Update(context.Context, int64, Edit, string) error      { return f.err }
func (f fakeRepo) Delete(context.Context, int64) error                    { return f.err }
func (f fakeRepo) ArchiveStale(context.Context, time.Time) (int64, error) { return 2, f.err }

func (f fakeRepo) Dispatch(_ context.Context, keywords []string) (uuid.UUID, error) {
	if f.keywords != nil {
		*f.keywords = keywords
	}
	return uuid.Nil, f.err
}

func call(t *testing.T, repo fakeRepo, role authkit.Role, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	gin.SetMode(gin.TestMode)
	v := mocks.NewVerifier(t)
	v.On("Verify", mock.Anything, "tok").Return(authkit.Claims{Subject: "u", Role: role}, nil).Maybe()
	req := httptest.NewRequestWithContext(context.Background(), method, path, strings.NewReader(body))
	if role != "" {
		req.Header.Set("Authorization", "Bearer tok")
	}
	rec := httptest.NewRecorder()
	NewHandler(repo, repo, rates, v, nil).ServeHTTP(rec, req)
	return rec
}

func TestRoutes(t *testing.T) {
	const c = "/api/v1/catalog"
	routes := []struct {
		method, path, body string
		min                authkit.Role
		status             int
	}{
		{http.MethodGet, c + "/vacancies?limit=500", "", authkit.RoleUser, 200},
		{http.MethodGet, c + "/vacancies/1", "", authkit.RoleUser, 200},
		{http.MethodPost, c + "/vacancies", `{"title":"t","link":"https://x.io/1"}`, authkit.RoleManager, 201},
		{http.MethodPatch, c + "/vacancies/1", `{"title":"t"}`, authkit.RoleManager, 204},
		{http.MethodDelete, c + "/vacancies/1", "", authkit.RoleManager, 204},
		{http.MethodGet, c + "/vacancies/1/history", "", authkit.RoleManager, 200},
		{http.MethodGet, c + "/stats", "", authkit.RoleManager, 200},
		{http.MethodGet, c + "/sources", "", authkit.RoleUser, 200},
		{http.MethodGet, c + "/runs", "", authkit.RoleManager, 200},
		{http.MethodPost, c + "/archive", `{"older_than_days":30}`, authkit.RoleAdmin, 200},
		{http.MethodPost, c + "/runs", `{"keywords":"go"}`, authkit.RoleManager, 202},
		{http.MethodGet, "/api/v1/analytics/report", "", authkit.RoleManager, 200},
	}
	for _, r := range routes {
		assert.Equal(t, 401, call(t, fakeRepo{}, "", r.method, r.path, r.body).Code, r.path)
		assert.Equal(t, r.status, call(t, fakeRepo{}, r.min, r.method, r.path, r.body).Code, r.path)
		if r.min != authkit.RoleUser {
			assert.Equal(t, 403, call(t, fakeRepo{}, authkit.RoleUser, r.method, r.path, r.body).Code, r.path)
		}
		for err, status := range map[error]int{ErrNotFound: 404, ErrConflict: 409, errors.New("pq: x"): 500} {
			rec := call(t, fakeRepo{err: err}, r.min, r.method, r.path, r.body)
			assert.Equal(t, status, rec.Code, r.path)
			assert.NotContains(t, rec.Body.String(), "pq:")
		}
	}
	for _, path := range []string{"salary-trend", "demand", "hubs", "formats"} {
		assert.Equal(t, 200, call(t, fakeRepo{}, "", http.MethodGet, "/api/v1/analytics/"+path, "").Code, path)
	}
}

func TestValidation(t *testing.T) {
	const c = "/api/v1/catalog"
	for _, r := range []struct{ method, path, body string }{
		{http.MethodGet, c + "/vacancies/x", ""},
		{http.MethodPost, c + "/vacancies", `{"title":"t","link":"not a link"}`},
		{http.MethodPost, c + "/vacancies", `[`},
		{http.MethodPatch, c + "/vacancies/1", `{"status":"gone"}`},
		{http.MethodPatch, c + "/vacancies/1", `{"title":""}`},
		{http.MethodPatch, c + "/vacancies/1", `[`},
		{http.MethodPost, c + "/archive", `{"older_than_days":0}`},
		{http.MethodPost, c + "/runs", `{"keywords":5}`},
		{http.MethodPost, c + "/runs", `{"keywords":"` + strings.Repeat("a", maxKeywords+1) + `"}`},
		{http.MethodGet, "/api/v1/analytics/hubs?from=yesterday", ""},
		{http.MethodGet, "/api/v1/analytics/hubs?from=2026-05-02&to=2026-05-01", ""},
	} {
		assert.Equal(t, 400, call(t, fakeRepo{}, authkit.RoleAdmin, r.method, r.path, r.body).Code, r.path+r.body)
	}
}

func TestOnlyModeratorsSeeOtherStatuses(t *testing.T) {
	var got Filter
	call(t, fakeRepo{filter: &got}, authkit.RoleUser, http.MethodGet, "/api/v1/catalog/vacancies?status=hidden", "")
	assert.Equal(t, "active", got.Status)
	assert.Equal(t, defaultPage, got.Limit)

	call(t, fakeRepo{filter: &got}, authkit.RoleManager, http.MethodGet,
		"/api/v1/catalog/vacancies?status=hidden&limit=-1", "")
	assert.Equal(t, "hidden", got.Status)
	assert.Equal(t, defaultPage, got.Limit)
}

func TestStartRunSplitsKeywords(t *testing.T) {
	var got []string
	rec := call(t, fakeRepo{keywords: &got}, authkit.RoleManager, http.MethodPost, "/api/v1/catalog/runs",
		`{"keywords":"  senior   golang "}`)

	assert.Equal(t, http.StatusAccepted, rec.Code)
	assert.Equal(t, []string{"senior", "golang"}, got)
}

func TestSearchByProfile(t *testing.T) {
	var got Filter
	rec := call(t, fakeRepo{filter: &got}, authkit.RoleUser, http.MethodGet,
		"/api/v1/catalog/vacancies?sort=match&my_stack=golang,docker&my_level=middle&my_city=Lviv&my_salary=3000", "")

	assert.Equal(t, http.StatusOK, rec.Code)
	assert.True(t, got.ByMatch)
	assert.Equal(
		t,
		Candidate{Skills: []string{"Go", "Docker"}, Level: "middle", City: "Lviv", Salary: 3000},
		got.Candidate,
	)

	rec = call(t, fakeRepo{filter: &got}, authkit.RoleUser, http.MethodGet, "/api/v1/catalog/vacancies", "")
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.False(t, got.ByMatch)
	assert.True(t, got.Candidate.Empty())

	// the fake vacancy names no technologies, so there is no percent to give; the level is still compared
	rec = call(t, fakeRepo{}, authkit.RoleUser, http.MethodGet, "/api/v1/catalog/vacancies/1?my_stack=go", "")
	assert.Contains(t, rec.Body.String(), `"match":{"percent":null`)

	rec = call(t, fakeRepo{}, authkit.RoleUser, http.MethodGet, "/api/v1/catalog/vacancies/1?my_level=middle", "")
	assert.Contains(t, rec.Body.String(), `"match":{"percent":50`)
}
