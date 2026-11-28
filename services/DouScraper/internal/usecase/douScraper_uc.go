package usecase

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/PuerkitoBio/goquery"
	outPkg "github.com/ReilEgor/Vaca/pkg"
	"github.com/ReilEgor/Vaca/services/DouScraper/internal/domain"
	"github.com/ReilEgor/Vaca/services/DouScraper/internal/resilience"
	"github.com/gocolly/colly"
	"github.com/google/uuid"
)

const (
	maxAttempts    = 3
	maxRunErrors   = 10
	requestTimeout = 20 * time.Second
	attemptKey     = "attempt"
	sourceName     = "dou.ua"
)

type DouInteractor struct {
	logger     *slog.Logger
	publisher  domain.ResultPublisher
	breaker    *resilience.Breaker
	baseURL    string
	retryDelay time.Duration
	pageDelay  time.Duration
}

func NewDouInteractor(publisher domain.ResultPublisher) *DouInteractor {
	return &DouInteractor{
		logger:     slog.With(slog.String("component", "DouInteractor")),
		publisher:  publisher,
		breaker:    resilience.NewBreaker(resilience.Defaults(), time.Now),
		baseURL:    "https://jobs.dou.ua",
		retryDelay: 2 * time.Second,
		pageDelay:  time.Second,
	}
}

// journal collects the counters of one run; colly calls back from several goroutines.
type journal struct {
	mu  sync.Mutex
	run outPkg.ScrapeRun
}

func (j *journal) update(change func(r *outPkg.ScrapeRun)) {
	j.mu.Lock()
	defer j.mu.Unlock()
	change(&j.run)
}

func addError(r *outPkg.ScrapeRun, msg string) {
	if len(r.Errors) < maxRunErrors {
		r.Errors = append(r.Errors, msg)
	}
}

// observe logs every request to the source, retries temporary failures and feeds the breaker.
func (i *DouInteractor) observe(ctx context.Context, c *colly.Collector, j *journal) {
	c.SetRequestTimeout(requestTimeout)
	c.OnRequest(func(r *colly.Request) {
		i.logger.Info("external request", slog.String("method", r.Method), slog.String("url", r.URL.String()))
		j.update(func(run *outPkg.ScrapeRun) { run.Requests++ })
	})
	c.OnResponse(func(r *colly.Response) {
		i.logger.Info("external response", slog.String("url", r.Request.URL.String()), slog.Int("status", r.StatusCode))
		i.breaker.Record(false)
	})
	c.OnError(func(r *colly.Response, err error) {
		link := r.Request.URL.String()
		i.logger.Warn("external request failed", slog.String("url", link),
			slog.Int("status", r.StatusCode), slog.Any("error", err))
		i.breaker.Record(true)

		attempt, _ := r.Request.Ctx.GetAny(attemptKey).(int)
		temporary := r.StatusCode == 0 || r.StatusCode == http.StatusTooManyRequests ||
			r.StatusCode >= http.StatusInternalServerError
		_, paused := i.breaker.Paused()
		if temporary && !paused && attempt+1 < maxAttempts && ctx.Err() == nil {
			r.Request.Ctx.Put(attemptKey, attempt+1)
			time.Sleep(i.retryDelay << attempt)
			if retryErr := r.Request.Retry(); retryErr == nil {
				return
			}
		}
		j.update(func(run *outPkg.ScrapeRun) {
			run.FailedRequests++
			addError(run, fmt.Sprintf("%s: %v", link, err))
		})
	})
}

// finish sets the outcome and publishes the journal entry; the journal never breaks the scrape.
func (i *DouInteractor) finish(ctx context.Context, run outPkg.ScrapeRun) {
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
	if err := i.publisher.PublishRun(ctx, run); err != nil {
		i.logger.Warn("cannot publish the run journal", slog.Any("error", err))
	}
}

type Section struct {
	Title   string
	Content []string
}

func (i *DouInteractor) Execute(ctx context.Context, task outPkg.ScrapeTask) error {
	i.logger.Info("starting DouInteractor", slog.String("url", task.ID.String()))

	j := &journal{run: outPkg.ScrapeRun{
		ID: uuid.New(), TaskID: task.ID, Source: sourceName, Keywords: task.Keyword, StartedAt: time.Now(),
		Errors: []string{},
	}}
	// A suspended source still answers the task with an empty result, so the task can complete.
	if until, paused := i.breaker.Paused(); paused {
		i.logger.Warn("source is paused after too many errors", slog.Time("until", until))
		j.run.Status = outPkg.RunPaused
		i.finish(ctx, j.run)
		return i.publisher.PublishResults(ctx, outPkg.ScrapeResult{TaskID: task.ID, Vacancies: []outPkg.Vacancy{}})
	}

	c := colly.NewCollector(
		colly.Async(true),
		colly.UserAgent("Mozilla/5.0 ..."),
	)

	_ = c.Limit(&colly.LimitRule{
		DomainGlob:  "*jobs.dou.ua*",
		Parallelism: 2,
		Delay:       i.pageDelay,
	})

	var (
		mu             sync.Mutex
		foundVacancies []outPkg.Vacancy
	)

	detailCollector := c.Clone()
	i.observe(ctx, c, j)
	i.observe(ctx, detailCollector, j)

	c.OnHTML("li.l-vacancy", func(e *colly.HTMLElement) {
		vacancyURL := e.ChildAttr("a.vt", "href")
		absURL := e.Request.AbsoluteURL(vacancyURL)

		if absURL != "" {
			ctxDetail := colly.NewContext()
			ctxDetail.Put("Company", e.ChildText("a.company"))

			detailCollector.Request("GET", absURL, nil, ctxDetail, nil)
		}
	})

	detailCollector.OnHTML("div.l-vacancy", func(e *colly.HTMLElement) {
		var requirements, about []string

		e.DOM.Find("h2, h3, p").Each(func(_ int, s *goquery.Selection) {
			text := strings.ToLower(s.Text())
			isReq := strings.Contains(text, "requirements") || strings.Contains(text, "вимоги")
			isAbout := strings.Contains(text, "about us") || strings.Contains(text, "про нас") || strings.Contains(text, "we offer")

			if isReq || isAbout {
				var target *[]string
				if isReq {
					target = &requirements
				} else {
					target = &about
				}

				next := s.Next()
				if next.Is("ul") {
					next.Find("li").Each(func(_ int, li *goquery.Selection) {
						*target = append(*target, "--"+strings.TrimSpace(li.Text()))
					})
				} else {
					*target = append(*target, strings.TrimSpace(next.Text()))
				}
			}
		})

		vacancy := outPkg.Vacancy{
			Link:         e.Request.URL.String(),
			Title:        strings.TrimSpace(e.ChildText("h1.g-h2")),
			Company:      e.Response.Ctx.Get("Company"),
			Location:     strings.TrimSpace(e.ChildText("span.place")),
			Description:  strings.TrimSpace(e.ChildText("div.b-typo.vacancy-section")),
			Requirements: strings.Join(requirements, "\n"),
			About:        strings.Join(about, "\n"),
		}

		// A page without a title means the markup changed or the page is not a vacancy.
		if vacancy.Title == "" {
			i.logger.Warn("parse error: no title", slog.String("url", vacancy.Link))
			i.breaker.Record(true)
			j.update(func(run *outPkg.ScrapeRun) {
				run.ParseErrors++
				addError(run, vacancy.Link+": no title found")
			})
			return
		}

		mu.Lock()
		foundVacancies = append(foundVacancies, vacancy)
		mu.Unlock()
	})

	searchURL := fmt.Sprintf("%s/vacancies/?search=%s", i.baseURL, url.QueryEscape(strings.Join(task.Keyword, " ")))
	if err := c.Visit(searchURL); err != nil {
		return fmt.Errorf("failed to visit: %w", err)
	}

	c.Wait()
	detailCollector.Wait()

	j.run.Found = len(foundVacancies)
	i.finish(ctx, j.run)

	return i.publisher.PublishResults(ctx, outPkg.ScrapeResult{TaskID: task.ID, Vacancies: foundVacancies})
}
