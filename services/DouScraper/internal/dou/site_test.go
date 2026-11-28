package dou

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ReilEgor/Vaca/scraperkit/fetch"
	"github.com/ReilEgor/Vaca/scraperkit/runner"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	outPkg "github.com/ReilEgor/Vaca/pkg"
)

type capture struct {
	mu      sync.Mutex
	results []outPkg.ScrapeResult
	runs    []outPkg.ScrapeRun
}

func (c *capture) PublishResults(_ context.Context, r outPkg.ScrapeResult) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.results = append(c.results, r)
	return nil
}

func (c *capture) PublishRun(_ context.Context, r outPkg.ScrapeRun) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.runs = append(c.runs, r)
	return nil
}

func scraper(url string, pub *capture, limit int) *runner.Runner {
	return runner.New("dou.ua", NewSite(fetch.Options{BaseURL: url}, limit), pub)
}

func entries(ids ...string) string {
	var b strings.Builder
	for _, id := range ids {
		fmt.Fprintf(&b, `<li class="l-vacancy"><a class="vt" href="/v/%s/?from=list">%s</a>`+
			`<a class="company">Acme</a><span class="salary">$1000</span><span class="cities">Київ</span></li>`, id, id)
	}
	return b.String()
}

// source imitates jobs.dou.ua: a first page, the "load more" endpoint and the vacancy pages.
func source(t *testing.T) (*httptest.Server, *sync.Map) {
	t.Helper()
	var flaky atomic.Int32
	asked := &sync.Map{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked.Store(r.Method+" "+r.URL.Path, r.URL.RawQuery)
		var body string
		switch r.URL.Path {
		case "/vacancies/":
			http.SetCookie(w, &http.Cookie{Name: "csrftoken", Value: "cookie", Path: "/"})
			body = `<ul>` + entries("ok", "flaky") + `</ul><div class="more-btn"></div><script>` +
				`CSRF_TOKEN = "tok"; window.XHR_VS_URL = "/vacancies/xhr-load/?x=1";</script>`
		case "/vacancies/xhr-load/":
			cookie, err := r.Cookie("csrftoken")
			assert.NoError(t, err)
			if err == nil {
				assert.Equal(t, "cookie", cookie.Value)
			}
			assert.Equal(t, "tok", r.FormValue("csrfmiddlewaretoken"))
			assert.Equal(t, "2", r.FormValue("count"), "the entries already served are skipped")
			assert.NotEmpty(t, r.Referer())
			assert.NoError(t, json.NewEncoder(w).Encode(map[string]any{
				"html": entries("broken", "gone", "ok"), "last": true, "num": 3,
			}))
			return
		case "/v/flaky/":
			if flaky.Add(1) == 1 {
				w.WriteHeader(http.StatusBadGateway)
				return
			}
			body = `<div class="l-vacancy"><h1 class="g-h2">Flaky Go</h1></div>`
		case "/v/ok/":
			body = `<div class="l-vacancy"><h1 class="g-h2">Go dev</h1><span class="place">Львів</span>` +
				`<span class="salary">$2000–3000</span><div class="vacancy-section"><p>Text</p></div></div>`
		case "/v/broken/":
			body = `<div class="l-vacancy"><p>markup changed</p></div>`
		default:
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_, err := w.Write([]byte("<html><body>" + body + "</body></html>"))
		assert.NoError(t, err)
	}))
	t.Cleanup(server.Close)
	return server, asked
}

func TestExecute(t *testing.T) {
	server, asked := source(t)
	pub := &capture{}

	require.NoError(t, scraper(server.URL, pub, 50).Execute(context.Background(),
		outPkg.ScrapeTask{Keyword: []string{"go"}}))

	require.Len(t, pub.results, 1)
	found := pub.results[0].Vacancies
	require.Len(t, found, 2, "a temporary error is retried, duplicates are read once")
	assert.Equal(t, outPkg.Vacancy{
		Link: server.URL + "/v/ok/", Title: "Go dev", Company: "Acme", Salary: "$2000–3000",
		Location: "Львів", Description: "Text",
	}, found[0])
	assert.Equal(t, "$1000", found[1].Salary, "the list fills what the page does not have")
	assert.Equal(t, "Київ", found[1].Location)

	query, _ := asked.Load("GET /vacancies/")
	assert.Equal(t, "search=go", query)

	require.Len(t, pub.runs, 1)
	run := pub.runs[0]
	assert.Equal(t, outPkg.RunPartial, run.Status)
	assert.Equal(t, 2, run.Found)
	assert.Equal(t, 1, run.ParseErrors)
	assert.Equal(t, 1, run.FailedRequests, "404 is not retried")
	assert.Equal(t, 7, run.Requests)
	assert.Len(t, run.Errors, 2)
	assert.Contains(t, strings.Join(run.Errors, " "), "/v/gone/")
}

func TestExecuteStopsAtTheLimit(t *testing.T) {
	server, asked := source(t)
	pub := &capture{}

	require.NoError(t, scraper(server.URL, pub, 2).Execute(context.Background(), outPkg.ScrapeTask{}))

	assert.Len(t, pub.results[0].Vacancies, 2)
	_, more := asked.Load("POST /vacancies/xhr-load/")
	assert.False(t, more)
	assert.Equal(t, outPkg.RunOK, pub.runs[0].Status)
}

func TestExecutePausesAFailingSource(t *testing.T) {
	var hits atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	t.Cleanup(server.Close)
	pub := &capture{}
	s := scraper(server.URL, pub, 10)

	for range 4 {
		require.NoError(t, s.Execute(context.Background(), outPkg.ScrapeTask{}))
	}
	before := hits.Load()
	require.NoError(t, s.Execute(context.Background(), outPkg.ScrapeTask{}))

	assert.Equal(t, before, hits.Load(), "a paused source is not requested")
	assert.Equal(t, outPkg.RunFailed, pub.runs[0].Status)
	assert.Equal(t, outPkg.RunPaused, pub.runs[len(pub.runs)-1].Status)
	assert.Len(t, pub.results, 5, "every task still gets an answer")
}

func TestExecuteKeepsAnInterruptedTask(t *testing.T) {
	server, _ := source(t)
	pub := &capture{}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	require.ErrorIs(t, scraper(server.URL, pub, 10).Execute(ctx, outPkg.ScrapeTask{}), context.Canceled)
	assert.Empty(t, pub.results)
}

func TestSchedule(t *testing.T) {
	assert.Equal(t, [][]string{{"golang"}, {"react", "native"}}, runner.ParseQueries(" golang, react native ,"))
	assert.Equal(t, [][]string{{}}, runner.ParseQueries(""))

	server, _ := source(t)
	pub := &capture{}
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()

	scraper(server.URL, pub, 1).Schedule(ctx, 100*time.Millisecond, runner.ParseQueries(""))

	assert.GreaterOrEqual(t, len(pub.results), 2, "at once and then by the interval")
	scraper(server.URL, pub, 1).Schedule(context.Background(), 0, nil) // a zero interval returns immediately
}
