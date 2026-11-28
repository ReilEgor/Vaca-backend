package runner

import (
	"fmt"

	outPkg "github.com/ReilEgor/Vaca/pkg"

	"github.com/ReilEgor/Vaca/scraperkit/resilience"
)

const maxRunErrors = 10

// Journal collects the counters of one run and feeds the breaker. It is the fetch.Observer of the run.
type Journal struct {
	breaker *resilience.Breaker
	run     outPkg.ScrapeRun
}

// Allow reports whether the source may be requested.
func (j *Journal) Allow() bool {
	_, paused := j.breaker.Paused()
	return !paused
}

// Request counts one request.
func (j *Journal) Request() { j.run.Requests++ }

// Outcome tells the breaker how a request ended.
func (j *Journal) Outcome(failed bool) { j.breaker.Record(failed) }

// Note keeps a message for the run report.
func (j *Journal) Note(message string) {
	if len(j.run.Errors) < maxRunErrors {
		j.run.Errors = append(j.run.Errors, message)
	}
}

// RequestFailed records a page that could not be loaded.
func (j *Journal) RequestFailed(link string, err error) {
	j.run.FailedRequests++
	j.Note(fmt.Sprintf("%s: %v", link, err))
}

// ParseFailed records a page that was loaded but not understood, which also counts against the source.
func (j *Journal) ParseFailed(link, message string) {
	j.run.ParseErrors++
	j.breaker.Record(true)
	j.Note(link + ": " + message)
}
