package djinni

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"github.com/ReilEgor/Vaca/scraperkit/fetch"
	"github.com/ReilEgor/Vaca/scraperkit/runner"
	"github.com/ReilEgor/Vaca/scraperkit/sections"

	outPkg "github.com/ReilEgor/Vaca/pkg"
)

// BaseURL is the production address of the source.
const BaseURL = "https://djinni.co"

// Site reads the newest vacancies of Djinni, or those matching the keywords.
type Site struct {
	options fetch.Options
	max     int
}

// NewSite reads at most maxVacancies offers a run.
func NewSite(options fetch.Options, maxVacancies int) *Site {
	if options.BaseURL == "" {
		options.BaseURL = BaseURL
	}
	return &Site{options: options, max: maxVacancies}
}

func searchURL(client *fetch.Client, keywords []string, page int) string {
	u := client.URL("jobs", "/")
	query := url.Values{}
	if words := strings.TrimSpace(strings.Join(keywords, " ")); words != "" {
		query.Set("all_keywords", words)
	}
	if page > 1 {
		query.Set("page", strconv.Itoa(page))
	}
	u.RawQuery = query.Encode()
	return u.String()
}

// Collect implements runner.Site by walking the pages of the list.
func (s *Site) Collect(ctx context.Context, journal *runner.Journal, keywords []string) ([]outPkg.Vacancy, error) {
	client, err := fetch.New(s.options, journal)
	if err != nil {
		return nil, fmt.Errorf("build client: %w", err)
	}

	found := &collected{client: client, journal: journal, max: s.max, seen: map[string]bool{}}
	for number := 1; len(found.vacancies) < s.max; number++ {
		link := searchURL(client, keywords, number)
		page, ok := s.page(ctx, client, journal, link, number)
		if !ok {
			break
		}
		if len(page.Jobs) == 0 {
			reportEmpty(journal, link, page, number == 1 && len(keywords) == 0)
			break
		}
		// Nothing new means the paging stopped working; do not loop on it.
		if found.add(link, page.Jobs) == 0 {
			break
		}
	}
	return found.vacancies, nil
}

// reportEmpty tells apart a search without results from a page the scraper no longer understands.
func reportEmpty(journal *runner.Journal, link string, page ListPage, newest bool) {
	switch {
	case page.Cards > 0:
		journal.ParseFailed(link, "the page has vacancies but no job data")
	case newest:
		// The unfiltered list is never empty, so the markup must have changed.
		journal.ParseFailed(link, "no vacancies on the list page")
	}
}

// collected gathers the vacancies of one run.
type collected struct {
	client    *fetch.Client
	journal   *runner.Journal
	max       int
	seen      map[string]bool
	vacancies []outPkg.Vacancy
}

// add keeps the unseen jobs of a page up to the limit and returns how many it kept.
func (c *collected) add(pageLink string, jobs []Job) (added int) {
	for _, job := range jobs {
		if len(c.vacancies) >= c.max {
			break
		}
		address, err := c.client.Resolve(job.Link, false)
		switch {
		case job.Title == "" || job.Link == "":
			c.journal.ParseFailed(pageLink, "a vacancy without a title or a link")
		case err != nil:
			c.journal.ParseFailed(job.Link, err.Error())
		case !c.seen[address]:
			c.seen[address] = true
			c.vacancies = append(c.vacancies, vacancy(job, address))
			added++
		}
	}
	return added
}

// page loads one page; false means the walk is over.
func (s *Site) page(
	ctx context.Context,
	client *fetch.Client,
	journal *runner.Journal,
	link string,
	number int,
) (ListPage, bool) {
	answer, err := client.Get(ctx, link)
	switch {
	case ctx.Err() != nil:
		return ListPage{}, false
	case errors.Is(err, fetch.ErrPaused):
		journal.Note("the source was paused during the run")
		return ListPage{}, false
	case err != nil:
		journal.RequestFailed(link, err)
		return ListPage{}, false
	// A page past the end redirects to the start of the unfiltered list.
	case number > 1 && answer.URL.Query().Get("page") != strconv.Itoa(number):
		return ListPage{}, false
	}
	page, err := ParseList(answer.Body)
	if err != nil {
		journal.ParseFailed(link, err.Error())
		return ListPage{}, false
	}
	return page, true
}

func vacancy(job Job, link string) outPkg.Vacancy {
	description, requirements, about := sections.SplitText(job.Description)
	return outPkg.Vacancy{
		Link:         link,
		Title:        job.Title,
		Company:      job.Company,
		Salary:       job.Salary,
		Location:     job.Location,
		Description:  description,
		Requirements: requirements,
		About:        about,
	}
}
