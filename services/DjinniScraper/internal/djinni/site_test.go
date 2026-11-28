package djinni

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/ReilEgor/Vaca/scraperkit/fetch"
	"github.com/ReilEgor/Vaca/scraperkit/runner"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	outPkg "github.com/ReilEgor/Vaca/pkg"
)

type capture struct {
	results []outPkg.ScrapeResult
	runs    []outPkg.ScrapeRun
}

func (c *capture) PublishResults(_ context.Context, r outPkg.ScrapeResult) error {
	c.results = append(c.results, r)
	return nil
}

func (c *capture) PublishRun(_ context.Context, r outPkg.ScrapeRun) error {
	c.runs = append(c.runs, r)
	return nil
}

// The markup below repeats the structure of djinni.co with invented content.
func listPage(postings []string, cards ...string) string {
	return `<html><head><script type="application/ld+json">[` + strings.Join(
		postings,
		",",
	) + `]</script></head><body>` +
		strings.Join(
			cards,
			"",
		) + `</body></html>`
}

func jobData(id int, extra string) string {
	return fmt.Sprintf(`{"@type":"JobPosting","identifier":%d,"title":"Go dev %d","url":"/jobs/%d-go/?from=x",`+
		`"hiringOrganization":{"name":"Acme"},"description":"Intro.\nВимоги\n- Go"%s}`, id, id, id, extra)
}

func card(id int, labels ...string) string {
	var spans strings.Builder
	for _, l := range labels {
		spans.WriteString(`<span class="d-inline-flex text-nowrap">` + l + `</span>`)
	}
	return fmt.Sprintf(`<div id="job-item-%d">%s</div>`, id, spans.String())
}

func TestParseList(t *testing.T) {
	page := listPage([]string{
		jobData(
			1,
			`,"jobLocationType":"TELECOMMUTE","baseSalary":{"currency":"USD","value":{"minValue":3000,"maxValue":5000}}`,
		),
		jobData(2, `,"jobLocation":{"address":{"addressCountry":"Україна","addressLocality":["Київ"]}}`),
		jobData(3, `,"jobLocation":[{"address":{"addressCountry":"Польща","addressLocality":[]}},`+
			`{"address":{"addressCountry":"Чехія"}}],"baseSalary":{"currency":"EUR","value":{"minValue":2000}}`),
	}, card(1, "Тільки віддалено"), card(2, "Гібридний формат роботи"), card(3, "Тільки офіс"))

	list, err := ParseList(page)

	require.NoError(t, err)
	require.Len(t, list.Jobs, 3)
	assert.Equal(t, 3, list.Cards)
	assert.Equal(t, "віддалено", list.Jobs[0].Location)
	assert.Equal(t, "$3000–$5000", list.Jobs[0].Salary)
	assert.Equal(t, "Київ, гібрид", list.Jobs[1].Location)
	assert.Empty(t, list.Jobs[1].Salary)
	assert.Equal(t, "Польща, Чехія", list.Jobs[2].Location)
	assert.Equal(t, "від 2000 EUR", list.Jobs[2].Salary)
}

// source imitates djinni.co: two pages, and a redirect to the unfiltered list past the end.
func source(t *testing.T) (*httptest.Server, *sync.Map) {
	t.Helper()
	asked := &sync.Map{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked.Store(r.URL.RawQuery, true)
		var body string
		switch r.URL.Query().Get("page") {
		case "":
			body = listPage([]string{jobData(1, ""), jobData(2, "")}, card(1), card(2))
		case "2":
			body = listPage([]string{jobData(2, ""), jobData(3, "")}, card(2), card(3))
		default:
			http.Redirect(w, r, "/jobs/", http.StatusFound)
			return
		}
		_, err := w.Write([]byte(body))
		assert.NoError(t, err)
	}))
	t.Cleanup(server.Close)
	return server, asked
}

func execute(t *testing.T, url string, limit int, keywords ...string) *capture {
	t.Helper()
	published := &capture{}
	site := NewSite(fetch.Options{BaseURL: url}, limit)
	require.NoError(t, runner.New("djinni.co", site, published).Execute(context.Background(),
		outPkg.ScrapeTask{Keyword: keywords}))
	require.Len(t, published.results, 1)
	require.Len(t, published.runs, 1)
	return published
}

func TestCollectWalksThePages(t *testing.T) {
	server, asked := source(t)

	published := execute(t, server.URL, 50, "go", "developer")

	found := published.results[0].Vacancies
	require.Len(t, found, 3, "a vacancy repeated on the next page is read once")
	assert.Equal(t, outPkg.Vacancy{
		Link: server.URL + "/jobs/1-go/", Title: "Go dev 1", Company: "Acme",
		Description: "Intro.", Requirements: "• Go",
	}, found[0])
	_, filtered := asked.Load("all_keywords=go+developer&page=2")
	assert.True(t, filtered)
	run := published.runs[0]
	assert.Equal(t, outPkg.RunOK, run.Status)
	assert.Equal(t, "djinni.co", run.Source)
	assert.Equal(t, 3, run.Requests, "the redirect past the end stops the walk")
}

func TestCollectStopsAtTheLimit(t *testing.T) {
	server, asked := source(t)

	published := execute(t, server.URL, 2)

	assert.Len(t, published.results[0].Vacancies, 2)
	_, more := asked.Load("page=2")
	assert.False(t, more)
}

func TestCollectReportsProblems(t *testing.T) {
	tests := map[string]struct {
		status      int
		body        string
		keywords    []string
		run         string
		parseErrors int
	}{
		"changed markup": {
			body:        listPage(nil, card(1)),
			keywords:    []string{"go"},
			run:         outPkg.RunFailed,
			parseErrors: 1,
		},
		"broken job data": {
			body:        `<script type="application/ld+json">{</script>`,
			run:         outPkg.RunFailed,
			parseErrors: 1,
		},
		"empty unfiltered list": {body: "<html></html>", run: outPkg.RunFailed, parseErrors: 1},
		"nothing matches":       {body: "<html></html>", keywords: []string{"cobol"}, run: outPkg.RunOK},
		"the source refuses":    {status: http.StatusForbidden, run: outPkg.RunFailed},
		"a link leaves the source": {
			body:        listPage([]string{`{"@type":"JobPosting","title":"x","url":"https://evil.example/1"}`}),
			run:         outPkg.RunFailed,
			parseErrors: 1,
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				if tt.status != 0 {
					w.WriteHeader(tt.status)
					return
				}
				_, err := w.Write([]byte(tt.body))
				assert.NoError(t, err)
			}))
			t.Cleanup(server.Close)

			published := execute(t, server.URL, 10, tt.keywords...)

			assert.Empty(t, published.results[0].Vacancies)
			assert.Equal(t, tt.run, published.runs[0].Status)
			assert.Equal(t, tt.parseErrors, published.runs[0].ParseErrors)
		})
	}
}
