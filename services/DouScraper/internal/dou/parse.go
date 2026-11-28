// Package dou reads the vacancy pages of jobs.dou.ua.
package dou

import (
	"regexp"
	"strings"

	"github.com/PuerkitoBio/goquery"
	"github.com/ReilEgor/Vaca/scraperkit/sections"
)

var (
	csrfPattern = regexp.MustCompile(`CSRF_TOKEN\s*=\s*"([^"]+)"`)
	morePattern = regexp.MustCompile(`XHR_VS_URL\s*=\s*"([^"]+)"`)
)

// Card is one entry of a vacancy list.
type Card struct {
	Title    string
	Link     string
	Company  string
	Salary   string
	Location string
	Summary  string
}

// ListPage is the first page of a search. MoreURL and Token are what the "load more" button needs.
type ListPage struct {
	Cards   []Card
	MoreURL string
	Token   string
	HasMore bool
}

// Detail is the content of a vacancy page.
type Detail struct {
	Title        string
	Salary       string
	Location     string
	Description  string
	Requirements string
	About        string
}

// text collapses every run of white space, including non-breaking spaces, into one space.
func text(s *goquery.Selection) string {
	return strings.Join(strings.Fields(s.First().Text()), " ")
}

// ParseCards reads the list entries of a page or of a "load more" fragment.
func ParseCards(doc *goquery.Document) []Card {
	var cards []Card
	doc.Find("li.l-vacancy").Each(func(_ int, li *goquery.Selection) {
		title := li.Find("a.vt")
		link, ok := title.Attr("href")
		if !ok || link == "" {
			return
		}
		cards = append(cards, Card{
			Title:    text(title),
			Link:     link,
			Company:  text(li.Find("a.company")),
			Salary:   text(li.Find("span.salary")),
			Location: text(li.Find("span.cities")),
			Summary:  text(li.Find("div.sh-info")),
		})
	})
	return cards
}

// ParseList reads the first page of a search; page is its HTML source.
func ParseList(doc *goquery.Document, page string) ListPage {
	list := ListPage{Cards: ParseCards(doc)}
	if m := csrfPattern.FindStringSubmatch(page); m != nil {
		list.Token = m[1]
	}
	if m := morePattern.FindStringSubmatch(page); m != nil {
		list.MoreURL = m[1]
	}
	list.HasMore = doc.Find("div.more-btn").Length() > 0 && list.MoreURL != "" && list.Token != ""
	return list
}

// ParseDetail reads a vacancy page. An empty title means the page is not a vacancy or the markup changed.
func ParseDetail(doc *goquery.Document) Detail {
	// "Hot" vacancies carry an extra class, which the class selector still matches.
	root := doc.Find("div.l-vacancy").First()
	d := Detail{
		Title:    text(root.Find("h1.g-h2")),
		Salary:   text(root.Find("span.salary")),
		Location: text(root.Find("span.place")),
	}
	d.Description, d.Requirements, d.About = sections.Split(root.Find("div.vacancy-section"))
	return d
}
