package usecase

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	outPkg "github.com/ReilEgor/Vaca/pkg"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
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

func scraper(url string, pub *capture) *DouInteractor {
	i := NewDouInteractor(pub)
	i.baseURL, i.retryDelay, i.pageDelay = url, 0, 0
	return i
}

func TestExecute(t *testing.T) {
	var flaky atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		var body string
		switch r.URL.Path {
		case "/vacancies/":
			for _, id := range []string{"ok", "flaky", "broken", "gone"} {
				body += fmt.Sprintf(`<li class="l-vacancy"><a class="vt" href="/v/%s">x</a>`+
					`<a class="company">Acme</a></li>`, id)
			}
		case "/v/flaky":
			if flaky.Add(1) == 1 {
				w.WriteHeader(http.StatusBadGateway)
				return
			}
			body = `<div class="l-vacancy"><h1 class="g-h2">Flaky Go</h1></div>`
		case "/v/ok":
			body = `<div class="l-vacancy"><h1 class="g-h2">Go dev</h1><span class="place">Kyiv</span></div>`
		case "/v/broken":
			body = `<div class="l-vacancy"><p>markup changed</p></div>`
		default:
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_, err := w.Write([]byte("<html><body>" + body + "</body></html>"))
		assert.NoError(t, err)
	}))
	t.Cleanup(server.Close)
	pub := &capture{}

	require.NoError(t, scraper(server.URL, pub).Execute(context.Background(),
		outPkg.ScrapeTask{Keyword: []string{"go"}}))

	require.Len(t, pub.results, 1)
	titles := []string{}
	for _, v := range pub.results[0].Vacancies {
		titles = append(titles, v.Title)
		assert.Equal(t, "Acme", v.Company)
	}
	assert.ElementsMatch(t, []string{"Go dev", "Flaky Go"}, titles, "a temporary error is retried")
	require.Len(t, pub.runs, 1)
	run := pub.runs[0]
	assert.Equal(t, outPkg.RunPartial, run.Status)
	assert.Equal(t, 2, run.Found)
	assert.Equal(t, 1, run.ParseErrors)
	assert.Equal(t, 1, run.FailedRequests, "404 is not retried")
	assert.Equal(t, 6, run.Requests)
	assert.Len(t, run.Errors, 2)
	assert.True(t, strings.Contains(strings.Join(run.Errors, " "), "/v/gone"))
}

func TestExecutePausesAFailingSource(t *testing.T) {
	var hits atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	t.Cleanup(server.Close)
	pub := &capture{}
	s := scraper(server.URL, pub)

	for n := range 4 {
		require.NoError(t, s.Execute(context.Background(),
			outPkg.ScrapeTask{Keyword: []string{fmt.Sprint(n)}}))
	}
	before := hits.Load()
	require.NoError(t, s.Execute(context.Background(), outPkg.ScrapeTask{}))

	assert.Equal(t, before, hits.Load(), "a paused source is not requested")
	assert.Equal(t, outPkg.RunFailed, pub.runs[0].Status)
	assert.Equal(t, outPkg.RunPaused, pub.runs[len(pub.runs)-1].Status)
	assert.Len(t, pub.results, 5, "every task still gets an answer")
}
