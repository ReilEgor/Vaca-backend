// Package djinni reads the vacancy list of djinni.co.
package djinni

import (
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/PuerkitoBio/goquery"
)

// Job is one vacancy of a list page.
type Job struct {
	Title       string
	Link        string
	Company     string
	Salary      string
	Location    string
	Description string
}

// ListPage is the content of one page of the list.
type ListPage struct {
	Jobs []Job
	// Cards is how many entries the page shows, to tell an empty result from changed markup.
	Cards int
}

// list reads a schema.org property that is one value or an array of them.
type list[T any] []T

// UnmarshalJSON implements json.Unmarshaler.
func (l *list[T]) UnmarshalJSON(data []byte) error {
	if strings.HasPrefix(string(data), "[") {
		var many []T
		if err := json.Unmarshal(data, &many); err != nil {
			return fmt.Errorf("read list: %w", err)
		}
		*l = many
		return nil
	}
	if string(data) == "null" {
		return nil
	}
	var one T
	if err := json.Unmarshal(data, &one); err != nil {
		return fmt.Errorf("read value: %w", err)
	}
	*l = list[T]{one}
	return nil
}

type place struct {
	Address struct {
		Country  list[string] `json:"addressCountry"`
		Locality list[string] `json:"addressLocality"`
	} `json:"address"`
}

// posting is the schema.org JobPosting the list page embeds for search engines. It carries the full text,
// so the vacancy pages do not have to be requested.
type posting struct {
	Type         string `json:"@type"`
	ID           int    `json:"identifier"`
	Title        string `json:"title"`
	URL          string `json:"url"`
	Description  string `json:"description"`
	LocationType string `json:"jobLocationType"`
	Organization struct {
		Name string `json:"name"`
	} `json:"hiringOrganization"`
	Places list[place] `json:"jobLocation"`
	Salary struct {
		Currency string `json:"currency"`
		Value    struct {
			Min float64 `json:"minValue"`
			Max float64 `json:"maxValue"`
		} `json:"value"`
	} `json:"baseSalary"`
}

func salary(p posting) string {
	low, high := p.Salary.Value.Min, p.Salary.Value.Max
	amount := func(v float64) string {
		sum := strconv.FormatFloat(v, 'f', -1, 64)
		if p.Salary.Currency == "USD" {
			return "$" + sum
		}
		return sum + " " + p.Salary.Currency
	}
	switch {
	case low > 0 && high > 0 && low != high:
		return amount(low) + "–" + amount(high)
	case low > 0 && high > 0:
		return amount(low)
	case low > 0:
		return "від " + amount(low)
	case high > 0:
		return "до " + amount(high)
	default:
		return ""
	}
}

// format is the way of working shown on the card.
func format(card *goquery.Selection, p posting) string {
	labels := strings.ToLower(card.Find("span.text-nowrap").Text())
	switch {
	case strings.Contains(labels, "гібрид") || strings.Contains(labels, "hybrid"):
		return "гібрид"
	case strings.Contains(labels, "віддален") || strings.Contains(labels, "remote") || p.LocationType == "TELECOMMUTE":
		return "віддалено"
	case strings.Contains(labels, "офіс") || strings.Contains(labels, "office"):
		return "офіс"
	default:
		return ""
	}
}

// location names the office cities, or countries, followed by the way of working, as in "Київ, віддалено".
func location(card *goquery.Selection, p posting) string {
	var parts []string
	for _, pl := range p.Places {
		names := pl.Address.Locality
		if len(names) == 0 {
			names = pl.Address.Country
		}
		for _, name := range names {
			if name != "" && !slices.Contains(parts, name) {
				parts = append(parts, name)
			}
		}
	}
	way := format(card, p)
	// "Office" says nothing more when the city is known: a place without a mark already means the office.
	if way != "" && (way != "офіс" || len(parts) == 0) {
		parts = append(parts, way)
	}
	return strings.Join(parts, ", ")
}

// ParseList reads a page of the list.
func ParseList(page string) (ListPage, error) {
	doc, err := goquery.NewDocumentFromReader(strings.NewReader(page))
	if err != nil {
		return ListPage{}, fmt.Errorf("read page: %w", err)
	}
	result := ListPage{Cards: doc.Find(`div[id^="job-item-"]`).Length()}

	var postings []posting
	var broken error
	doc.Find(`script[type="application/ld+json"]`).Each(func(_ int, script *goquery.Selection) {
		var found list[posting]
		if err := json.Unmarshal([]byte(script.Text()), &found); err != nil {
			broken = err
			return
		}
		postings = append(postings, found...)
	})

	for _, p := range postings {
		if p.Type != "JobPosting" {
			continue
		}
		card := doc.Find("#job-item-" + strconv.Itoa(p.ID))
		result.Jobs = append(result.Jobs, Job{
			Title:       strings.TrimSpace(p.Title),
			Link:        p.URL,
			Company:     strings.TrimSpace(p.Organization.Name),
			Salary:      salary(p),
			Location:    location(card, p),
			Description: p.Description,
		})
	}
	if len(result.Jobs) == 0 && broken != nil {
		return result, fmt.Errorf("read job data: %w", broken)
	}
	return result, nil
}
