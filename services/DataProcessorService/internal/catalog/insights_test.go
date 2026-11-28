package catalog

import (
	"net/http"
	"testing"

	"github.com/ReilEgor/Vaca/authkit"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func months(medians ...int) []TrendPoint {
	names := []string{"2025-11", "2025-12", "2026-01", "2026-02"}
	points := make([]TrendPoint, len(medians))
	for i, median := range medians {
		points[i] = TrendPoint{Month: names[i], Median: median}
	}
	return points
}

func TestGrowth(t *testing.T) {
	assert.Nil(t, growth(months(2000)).ChangePercent, "one month shows no change")
	assert.Nil(t, growth(months(2000, 0)).ChangePercent, "a month without salaries does not count")

	two := growth(months(2000, 2500))
	require.NotNil(t, two.ChangePercent)
	assert.InDelta(t, 25.0, *two.ChangePercent, 0.001)
	assert.Nil(t, two.Forecast, "two months are not enough to forecast")

	three := growth(months(1000, 1100, 1200))
	assert.Equal(t, &Forecast{Month: "2026-02", Median: 1300}, three.Forecast)

	gap := growth(months(1000, 0, 1200, 1300))
	assert.Equal(t, &Forecast{Month: "2026-03", Median: 1400}, gap.Forecast, "the months keep their distance")

	assert.Zero(t, growth(months(5000, 2000, 100)).Forecast.Median, "a salary cannot be negative")
}

func TestRulesValidate(t *testing.T) {
	valid := Rules{MinSample: 3, SalaryFloor: 100, SalaryCeiling: 20000, RefreshMinutes: 15}
	require.NoError(t, valid.Validate())
	for name, change := range map[string]func(*Rules){
		"sample":   func(r *Rules) { r.MinSample = 0 },
		"floor":    func(r *Rules) { r.SalaryFloor = -1 },
		"bounds":   func(r *Rules) { r.SalaryCeiling = 100 },
		"ceiling":  func(r *Rules) { r.SalaryCeiling = maxSalaryBound + 1 },
		"interval": func(r *Rules) { r.RefreshMinutes = 0 },
		"sources":  func(r *Rules) { r.ExcludedSources = make([]string, maxExcluded+1) },
	} {
		r := valid
		change(&r)
		assert.ErrorIs(t, r.Validate(), ErrInvalidInput, name)
	}
}

func TestInsightRoutes(t *testing.T) {
	const a = "/api/v1/analytics"
	assert.Equal(t, 200, call(t, fakeRepo{}, "", http.MethodGet, a+"/insights", "").Code)
	assert.Equal(t, 200, call(t, fakeRepo{}, "", http.MethodGet, a+"/skills?ids=1,2", "").Code)
	for _, path := range []string{"/skills", "/skills?ids=x", "/skills?ids=1,"} {
		assert.Equal(t, 400, call(t, fakeRepo{}, "", http.MethodGet, a+path, "").Code, path)
	}

	const rules = `{"min_sample":3,"salary_floor_usd":100,"salary_ceiling_usd":20000,"refresh_minutes":15}`
	for _, r := range []struct {
		method, path, body string
		status             int
	}{
		{http.MethodGet, a + "/rules", "", 200},
		{http.MethodPut, a + "/rules", rules, 204},
		{http.MethodPost, a + "/refresh", "", 204},
	} {
		assert.Equal(t, 401, call(t, fakeRepo{}, "", r.method, r.path, r.body).Code, r.path)
		assert.Equal(t, 403, call(t, fakeRepo{}, authkit.RoleManager, r.method, r.path, r.body).Code, r.path)
		assert.Equal(t, r.status, call(t, fakeRepo{}, authkit.RoleAdmin, r.method, r.path, r.body).Code, r.path)
	}
	assert.Equal(t, 400, call(t, fakeRepo{}, authkit.RoleAdmin, http.MethodPut, a+"/rules", `{}`).Code)
	assert.Equal(t, 400, call(t, fakeRepo{}, authkit.RoleAdmin, http.MethodPut, a+"/rules", `[`).Code)
}
