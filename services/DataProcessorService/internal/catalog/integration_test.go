//go:build integration

package catalog

import (
	"context"
	"net/url"
	"testing"
	"time"

	"github.com/ReilEgor/Vaca/dbkit"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"

	outPkg "github.com/ReilEgor/Vaca/pkg"
	tcpostgres "github.com/testcontainers/testcontainers-go/modules/postgres"
)

func newTestStore(t *testing.T) *Store {
	t.Helper()
	ctx := context.Background()
	container, err := tcpostgres.Run(ctx, "postgres:16-alpine",
		tcpostgres.WithDatabase("v"), tcpostgres.WithUsername("test"), tcpostgres.WithPassword("test"),
		testcontainers.WithWaitStrategy(wait.ForLog("database system is ready to accept connections").
			WithOccurrence(2).WithStartupTimeout(60*time.Second)))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, container.Terminate(context.WithoutCancel(ctx))) })
	dsn, err := container.ConnectionString(ctx, "sslmode=disable")
	require.NoError(t, err)
	pool, cleanup, err := dbkit.Open(ctx, dsn, Schema)
	require.NoError(t, err)
	t.Cleanup(cleanup)
	return NewStore(pool, rates)
}

func TestRankedSearch(t *testing.T) {
	ctx := context.Background()
	store := newTestStore(t)
	add := func(title, requirements, salary string) {
		v, ok := Normalize(outPkg.Vacancy{
			Title: title, Company: title, Location: "Remote", Requirements: requirements, Salary: salary,
			Link: "https://jobs.dou.ua/" + url.PathEscape(title),
		}, Rates{UAHPerUSD: 40, EURToUSD: 1.1})
		require.True(t, ok)
		_, err := store.Create(ctx, v, "")
		require.NoError(t, err)
	}
	add("Senior PHP developer", "PHP, MySQL", "$2000")
	add("Middle Go developer", "golang, docker", "$3500")
	add("Middle backend developer", "golang, kafka", "$3500")

	add("Office manager", "documents", "$3500")

	f := Filter{Status: "active", Limit: 2, ByMatch: true, Candidate: NewCandidate("Go, Docker", "middle", "", 3000)}
	best, total, err := store.Search(ctx, f)
	require.NoError(t, err)
	assert.EqualValues(t, 4, total)
	require.Len(t, best, 2)
	assert.Equal(t, "Middle Go developer", best[0].Title)
	assert.Equal(t, 100, best[0].Match.rank())
	assert.Equal(t, "Middle backend developer", best[1].Title)
	assert.Equal(t, []string{"Kafka"}, best[1].Match.Missing)

	f.Offset = 2
	rest, _, err := store.Search(ctx, f)
	require.NoError(t, err)
	require.Len(t, rest, 2)
	assert.Equal(t, "Senior PHP developer", rest[0].Title)
	assert.Equal(t, "Office manager", rest[1].Title, "a vacancy without technologies comes last")
	assert.Nil(t, rest[1].Match.Percent)

	f.Offset = 10
	none, _, err := store.Search(ctx, f)
	require.NoError(t, err)
	assert.Empty(t, none)

	// without sorting by match the percent is still shown, newest first
	f.Offset, f.ByMatch = 0, false
	newest, _, err := store.Search(ctx, f)
	require.NoError(t, err)
	assert.Equal(t, "Office manager", newest[0].Title)
	assert.NotNil(t, newest[0].Match)

	// technologies stored by an older dictionary are recalculated, manual corrections are not
	_, err = store.db.Exec(ctx, `UPDATE vacancies SET skills = '{}'`)
	require.NoError(t, err)
	_, err = store.db.Exec(ctx, `UPDATE vacancies SET manually_edited = TRUE WHERE title = 'Senior PHP developer'`)
	require.NoError(t, err)
	changed, err := store.Retag(ctx)
	require.NoError(t, err)
	assert.Equal(t, 2, changed)
	changed, err = store.Retag(ctx)
	require.NoError(t, err)
	assert.Zero(t, changed)
	found, _, err := store.Search(ctx, Filter{Status: "active", Skill: "kafka", Limit: 10})
	require.NoError(t, err)
	assert.Len(t, found, 1)
}

func TestStore(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	goDev := outPkg.Vacancy{
		Title: "Senior Golang Developer", Company: "Acme", Location: "Київ", Salary: "$4000-5000",
		Link: "https://jobs.dou.ua/v/1", Requirements: "PostgreSQL, Docker",
	}
	javaDev := outPkg.Vacancy{
		Title: "Java Developer", Company: "Beta", Location: "Lviv remote", Salary: "$3000",
		Link: "https://djinni.co/v/2", Description: "we also like golang",
	}
	copyOfGo := goDev
	copyOfGo.Link = "https://djinni.co/v/9"
	save := func(v ...outPkg.Vacancy) {
		require.NoError(t, store.SaveBatch(ctx, outPkg.ScrapeResult{TaskID: uuid.New(), Vacancies: v}))
	}
	search := func(f Filter) []Item {
		if f.Status == "" {
			f.Status = "active"
		}
		f.Limit = 10
		items, total, err := store.Search(ctx, f)
		require.NoError(t, err)
		require.EqualValues(t, len(items), total)
		return items
	}

	save(goDev, javaDev, copyOfGo, goDev, outPkg.Vacancy{Title: "no link"})
	all := search(Filter{})
	require.Len(t, all, 2, "duplicates by link and by content, and broken records, are not stored")

	ranked := search(Filter{Query: "golang"})
	require.Len(t, ranked, 2)
	assert.Equal(t, goDev.Link, ranked[0].Link, "a title match ranks above a description match")
	assert.Len(t, search(Filter{Skill: "postgresql"}), 1)
	assert.Len(t, search(Filter{Location: "kyiv"}), 1, "the canonical city matches too")
	assert.Len(t, search(Filter{Source: "djinni.co"}), 1)
	assert.Len(t, search(Filter{WorkFormat: FormatRemote}), 1)
	assert.Len(t, search(Filter{Experience: LevelSenior}), 1)
	assert.Empty(t, search(Filter{Location: "%"}))

	id := ranked[0].ID
	goDev.Salary = "$6000"
	save(goDev)
	got, err := store.Get(ctx, id, false)
	require.NoError(t, err)
	assert.Equal(t, 6000, got.SalaryMax)
	history, err := store.History(ctx, id)
	require.NoError(t, err)
	require.Len(t, history, 1)
	assert.Equal(t, "$4000-5000", history[0].Previous["salary"])

	title, hidden, location := "Go Engineer", "hidden", "Dnipro"
	require.NoError(t, store.Update(ctx, id, Edit{Title: &title, Location: &location}, "manager-1"))
	save(goDev)
	got, err = store.Get(ctx, id, false)
	require.NoError(t, err)
	assert.Equal(t, "Go Engineer", got.Title, "the scraper does not undo a manual correction")
	require.NoError(t, store.Update(ctx, id, Edit{Status: &hidden}, "manager-1"))
	_, err = store.Get(ctx, id, false)
	require.ErrorIs(t, err, ErrNotFound)
	_, err = store.Get(ctx, id, true)
	require.NoError(t, err)
	require.ErrorIs(t, store.Update(ctx, 999999, Edit{Title: &title}, "m"), ErrNotFound)

	n, err := store.ArchiveStale(ctx, time.Now().Add(time.Hour))
	require.NoError(t, err)
	assert.EqualValues(t, 1, n)
	assert.Len(t, search(Filter{Status: "archived"}), 1)
	save(javaDev)
	assert.Len(t, search(Filter{}), 1, "a vacancy seen again is reactivated")

	manual, ok := Normalize(outPkg.Vacancy{Title: "QA", Link: "https://example.com/qa"}, rates)
	require.True(t, ok)
	manualID, err := store.Create(ctx, manual, "testing")
	require.NoError(t, err)
	_, err = store.Create(ctx, manual, "testing")
	require.ErrorIs(t, err, ErrConflict)
	require.NoError(t, store.Delete(ctx, manualID))
	require.ErrorIs(t, store.Delete(ctx, manualID), ErrNotFound)

	stats, err := store.Stats(ctx)
	require.NoError(t, err)
	assert.Len(t, stats, 2)

	period := AnalyticsFilter{From: time.Now().AddDate(0, -1, 0), To: time.Now().AddDate(0, 0, 1)}
	stale, err := store.Report(ctx, period)
	require.NoError(t, err)
	assert.Empty(t, stale.Trend, "the statistics change only when they are recalculated")
	require.NoError(t, store.Refresh(ctx))
	report, err := store.Report(ctx, period)
	require.NoError(t, err)
	require.Len(t, report.Trend, 1)
	assert.Equal(t, 3000, report.Trend[0].Median, "the hidden vacancy is excluded")
	require.NotEmpty(t, report.Demand)
	require.Len(t, report.Hubs, 1)
	assert.Equal(t, "Lviv", report.Hubs[0].Name)
	require.Len(t, report.Formats, 1)

	period.Skill = "rust"
	empty, err := store.SalaryTrend(ctx, period)
	require.NoError(t, err)
	assert.Empty(t, empty)
}

func TestAnalyticsRulesAndInsights(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	vacancy := func(n, company, salary, link string) outPkg.Vacancy {
		return outPkg.Vacancy{
			Title: n, Company: company, Location: "Київ", Salary: salary, Link: link, Requirements: "Docker",
		}
	}
	require.NoError(t, store.SaveBatch(ctx, outPkg.ScrapeResult{TaskID: uuid.New(), Vacancies: []outPkg.Vacancy{
		vacancy("Go one", "Acme", "$1000", "https://jobs.dou.ua/v/1"),
		vacancy("Go two", "Acme", "$3000", "https://djinni.co/v/2"),
		vacancy("Go three", "Beta", "$90000", "https://djinni.co/v/3"),
	}}))
	_, err := store.db.Exec(ctx,
		`UPDATE vacancies SET created_at = NOW() - INTERVAL '45 days' WHERE url = 'https://jobs.dou.ua/v/1'`)
	require.NoError(t, err)
	require.NoError(t, store.Refresh(ctx))
	period := AnalyticsFilter{From: time.Now().AddDate(0, -6, 0), To: time.Now().AddDate(0, 0, 1)}

	rules, err := store.Rules(ctx)
	require.NoError(t, err)
	assert.Equal(t, 1, rules.MinSample)

	insights, err := store.Insights(ctx, period)
	require.NoError(t, err)
	require.Len(t, insights.SalaryGrowth.Points, 2)
	require.NotNil(t, insights.SalaryGrowth.ChangePercent)
	assert.InDelta(t, 200.0, *insights.SalaryGrowth.ChangePercent, 0.001, "the outlier is above the ceiling")
	require.NotEmpty(t, insights.Leaders)
	assert.Equal(t, "Acme", insights.Leaders[0].Name)
	require.NotEmpty(t, insights.Trending)
	assert.Equal(t, Trend{Name: "Docker", Current: 2, Previous: 1}, insights.Trending[0])
	assert.False(t, insights.UpdatedAt.IsZero())

	items, _, err := store.Search(ctx, Filter{Status: "active", Limit: 10})
	require.NoError(t, err)
	skills, err := store.SkillsOf(ctx, []int64{items[0].ID, items[1].ID, 999999})
	require.NoError(t, err)
	require.NotEmpty(t, skills)
	assert.Equal(t, SkillCount{Name: "Docker", Vacancies: 2}, skills[0])

	rules.MinSample, rules.ExcludedSources = 2, []string{"dou.ua"}
	require.NoError(t, store.SaveRules(ctx, *rules))
	hubs, err := store.Hubs(ctx, period)
	require.NoError(t, err)
	require.Len(t, hubs, 1)
	assert.EqualValues(t, 2, hubs[0].Vacancies, "the excluded source is not counted")
	assert.Zero(t, hubs[0].Median, "one salary is fewer than the rules ask for")

	rules.SalaryCeiling = 0
	require.ErrorIs(t, store.SaveRules(ctx, *rules), ErrInvalidInput)

	due, err := store.RefreshIfDue(ctx)
	require.NoError(t, err)
	assert.False(t, due)
	_, err = store.db.Exec(ctx, `UPDATE analytics_rules SET refreshed_at = NOW() - INTERVAL '1 day'`)
	require.NoError(t, err)
	due, err = store.RefreshIfDue(ctx)
	require.NoError(t, err)
	assert.True(t, due)
}

func TestMigrationsAreRepeatableOnAHandMadeSchema(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	_, err := store.db.Exec(ctx, "DELETE FROM "+Schema.Table)
	require.NoError(t, err)

	require.NoError(t, dbkit.Migrate(ctx, store.db, Schema))
}

func TestScrapeRuns(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Microsecond)
	run := outPkg.ScrapeRun{
		ID: uuid.New(), TaskID: uuid.New(), Source: "dou.ua", Status: outPkg.RunPartial, Requests: 3,
		Found: 2, Errors: []string{"boom"}, StartedAt: now, FinishedAt: now,
	}
	require.NoError(t, store.SaveRun(ctx, run))
	require.NoError(t, store.SaveRun(ctx, run), "a redelivery is ignored")

	got, err := store.Runs(ctx, "", now.Add(-time.Hour), now.Add(time.Hour))
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.Equal(t, []string{"boom"}, got[0].Errors)
	assert.Equal(t, 2, got[0].Found)

	sources, err := store.Sources(ctx)
	require.NoError(t, err)
	require.Len(t, sources, 1, "a scraped source is listed even without vacancies")
	assert.Equal(t, "dou.ua", sources[0].Name)
	require.NotNil(t, sources[0].LastStatus)
	assert.Equal(t, outPkg.RunPartial, *sources[0].LastStatus)

	none, err := store.Runs(ctx, "djinni.co", now.Add(-time.Hour), now.Add(time.Hour))
	require.NoError(t, err)
	assert.Empty(t, none)
}
