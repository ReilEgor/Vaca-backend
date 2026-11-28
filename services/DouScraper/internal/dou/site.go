package dou

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/ReilEgor/Vaca/scraperkit/fetch"
	"github.com/ReilEgor/Vaca/scraperkit/runner"

	outPkg "github.com/ReilEgor/Vaca/pkg"
)

// Site reads the newest vacancies of DOU, or those matching the keywords.
type Site struct {
	options fetch.Options
	max     int
}

// NewSite reads at most maxVacancies offers a run.
func NewSite(options fetch.Options, maxVacancies int) *Site {
	return &Site{options: options, max: maxVacancies}
}

// Collect implements runner.Site: the list first, then every vacancy page.
func (s *Site) Collect(ctx context.Context, journal *runner.Journal, keywords []string) ([]outPkg.Vacancy, error) {
	client, err := NewClient(s.options, journal)
	if err != nil {
		return nil, fmt.Errorf("build client: %w", err)
	}
	return s.details(ctx, client, journal, s.cards(ctx, client, journal, keywords)), nil
}

func (s *Site) details(
	ctx context.Context,
	client *Client,
	journal *runner.Journal,
	cards []Card,
) []outPkg.Vacancy {
	vacancies := make([]outPkg.Vacancy, 0, len(cards))
	for _, card := range cards {
		detail, err := client.Detail(ctx, card.Link)
		switch {
		case ctx.Err() != nil:
			return vacancies
		case errors.Is(err, fetch.ErrPaused):
			journal.Note("the source was paused during the run")
			return vacancies
		case err != nil:
			journal.RequestFailed(card.Link, err)
		case detail.Title == "":
			slog.Warn("parse error: no title", slog.String("url", card.Link))
			journal.ParseFailed(card.Link, "no title found")
		default:
			vacancies = append(vacancies, merge(card, detail))
		}
	}
	return vacancies
}

// cards reads the list until the limit, the end of the results or a failure.
func (s *Site) cards(
	ctx context.Context,
	client *Client,
	journal *runner.Journal,
	keywords []string,
) []Card {
	searchURL := client.SearchURL(keywords)
	page, err := client.List(ctx, searchURL)
	if err != nil {
		journal.RequestFailed(searchURL, err)
		return nil
	}
	if len(page.Cards) == 0 && len(keywords) == 0 {
		// The unfiltered list is never empty, so the markup must have changed.
		journal.ParseFailed(searchURL, "no vacancies on the list page")
	}

	var cards []Card
	seen := map[string]bool{}
	add := func(batch []Card) (added int) {
		for _, card := range batch {
			link, err := client.Resolve(card.Link, false)
			if err != nil {
				journal.ParseFailed(card.Link, err.Error())
				continue
			}
			if !seen[link] && len(cards) < s.max {
				seen[link] = true
				card.Link = link
				cards = append(cards, card)
				added++
			}
		}
		return added
	}
	add(page.Cards)

	// loaded counts the entries the site has served, which is what the next request asks to skip.
	loaded, last := len(page.Cards), !page.HasMore
	for !last && len(cards) < s.max {
		batch, end, err := client.More(ctx, page, searchURL, loaded)
		if err != nil {
			journal.RequestFailed(page.MoreURL, err)
			break
		}
		loaded += len(batch)
		// Nothing new means the paging stopped working; do not loop on it.
		last = add(batch) == 0 || end
	}
	return cards
}

func first(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

func merge(card Card, detail Detail) outPkg.Vacancy {
	return outPkg.Vacancy{
		Link:         card.Link,
		Title:        detail.Title,
		Company:      card.Company,
		Salary:       first(detail.Salary, card.Salary),
		Location:     first(detail.Location, card.Location),
		Description:  first(detail.Description, card.Summary),
		Requirements: detail.Requirements,
		About:        detail.About,
	}
}
