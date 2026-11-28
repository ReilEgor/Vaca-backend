// Package runner runs a scrape of one source from a task to the published result.
package runner

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/google/uuid"

	outPkg "github.com/ReilEgor/Vaca/pkg"

	"github.com/ReilEgor/Vaca/scraperkit/resilience"
)

// Site reads the vacancies of one source.
type Site interface {
	// Collect returns what could be read; failures of the source go to the journal. The error is kept
	// for a scraper that cannot work at all.
	Collect(ctx context.Context, journal *Journal, keywords []string) ([]outPkg.Vacancy, error)
}

// Publisher sends the outcome of a run further.
type Publisher interface {
	PublishResults(ctx context.Context, result outPkg.ScrapeResult) error
	PublishRun(ctx context.Context, run outPkg.ScrapeRun) error
}

// Runner executes the tasks of one source.
type Runner struct {
	source    string
	site      Site
	publisher Publisher
	breaker   *resilience.Breaker
	logger    *slog.Logger
	// mu runs one scrape at a time, so tasks and the schedule do not multiply the load on the source.
	mu sync.Mutex
}

// New builds a runner of the source with the given name.
func New(source string, site Site, publisher Publisher) *Runner {
	return &Runner{
		source:    source,
		site:      site,
		publisher: publisher,
		breaker:   resilience.NewBreaker(resilience.Defaults(), time.Now),
		logger:    slog.With(slog.String("component", "runner"), slog.String("source", source)),
	}
}

// finish sets the outcome and publishes the journal entry; the journal never breaks the scrape.
func (r *Runner) finish(ctx context.Context, run outPkg.ScrapeRun) {
	run.FinishedAt = time.Now()
	if run.Status == "" {
		switch {
		case run.FailedRequests == 0 && run.ParseErrors == 0:
			run.Status = outPkg.RunOK
		case run.Found > 0:
			run.Status = outPkg.RunPartial
		default:
			run.Status = outPkg.RunFailed
		}
	}
	if err := r.publisher.PublishRun(ctx, run); err != nil {
		r.logger.Warn("cannot publish the run journal", slog.Any("error", err))
	}
}

// Execute scrapes the offers of the task and publishes them. Failures of the source end up in the
// journal; an error is returned only when the task should be delivered again.
func (r *Runner) Execute(ctx context.Context, task outPkg.ScrapeTask) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.logger.Info("starting a run", slog.String("task_id", task.ID.String()), slog.Any("keywords", task.Keyword))
	keywords := task.Keyword
	if keywords == nil {
		keywords = []string{}
	}
	journal := &Journal{breaker: r.breaker, run: outPkg.ScrapeRun{
		ID: uuid.New(), TaskID: task.ID, Source: r.source, Keywords: keywords, StartedAt: time.Now(),
		Errors: []string{},
	}}

	vacancies := []outPkg.Vacancy{}
	// A suspended source still answers the task with an empty result, so the task can complete.
	if until, paused := r.breaker.Paused(); paused {
		r.logger.Warn("source is paused after too many errors", slog.Time("until", until))
		journal.run.Status = outPkg.RunPaused
	} else {
		found, err := r.site.Collect(ctx, journal, keywords)
		if err != nil {
			return fmt.Errorf("collect vacancies: %w", err)
		}
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("the run was interrupted: %w", err)
		}
		vacancies = append(vacancies, found...)
	}

	journal.run.Found = len(vacancies)
	r.finish(ctx, journal.run)
	result := outPkg.ScrapeResult{TaskID: task.ID, Vacancies: vacancies}
	if err := r.publisher.PublishResults(ctx, result); err != nil {
		return fmt.Errorf("publish results: %w", err)
	}
	return nil
}
