package dou

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/PuerkitoBio/goquery"
	"github.com/ReilEgor/Vaca/scraperkit/fetch"
)

// BaseURL is the production address of the source.
const BaseURL = "https://jobs.dou.ua"

// Client knows the requests of DOU. One Client serves one run, because the cookies and the CSRF token
// belong to a visit.
type Client struct {
	*fetch.Client
}

// NewClient builds a client for one run.
func NewClient(options fetch.Options, observer fetch.Observer) (*Client, error) {
	if options.BaseURL == "" {
		options.BaseURL = BaseURL
	}
	client, err := fetch.New(options, observer)
	if err != nil {
		return nil, fmt.Errorf("build client: %w", err)
	}
	return &Client{Client: client}, nil
}

// SearchURL is the list of the vacancies matching the keywords, or of the newest ones.
func (c *Client) SearchURL(keywords []string) string {
	u := c.URL("vacancies", "/")
	if query := strings.TrimSpace(strings.Join(keywords, " ")); query != "" {
		u.RawQuery = url.Values{"search": {query}}.Encode()
	}
	return u.String()
}

// List loads the first page of a search.
func (c *Client) List(ctx context.Context, link string) (ListPage, error) {
	page, err := c.Get(ctx, link)
	if err != nil {
		return ListPage{}, fmt.Errorf("load list: %w", err)
	}
	doc, err := goquery.NewDocumentFromReader(strings.NewReader(page.Body))
	if err != nil {
		return ListPage{}, fmt.Errorf("read list: %w", err)
	}
	return ParseList(doc, page.Body), nil
}

// More does what the "load more" button does: it returns the entries after the first loaded ones and
// reports whether they were the last.
func (c *Client) More(ctx context.Context, page ListPage, referer string, loaded int) ([]Card, bool, error) {
	link, err := c.Resolve(page.MoreURL, true)
	if err != nil {
		return nil, true, fmt.Errorf("address of more entries: %w", err)
	}
	form := url.Values{"csrfmiddlewaretoken": {page.Token}, "count": {strconv.Itoa(loaded)}}
	headers := map[string]string{
		"Content-Type":     "application/x-www-form-urlencoded",
		"Referer":          referer,
		"X-Requested-With": "XMLHttpRequest",
	}
	received, err := c.Do(ctx, http.MethodPost, link, headers, []byte(form.Encode()))
	if err != nil {
		return nil, true, fmt.Errorf("load more entries: %w", err)
	}
	var answer struct {
		HTML string `json:"html"`
		Last bool   `json:"last"`
	}
	if err = json.Unmarshal([]byte(received.Body), &answer); err != nil {
		return nil, true, fmt.Errorf("read more entries: %w", err)
	}
	doc, err := goquery.NewDocumentFromReader(strings.NewReader("<ul>" + answer.HTML + "</ul>"))
	if err != nil {
		return nil, true, fmt.Errorf("read more entries: %w", err)
	}
	return ParseCards(doc), answer.Last, nil
}

// Detail loads one vacancy page.
func (c *Client) Detail(ctx context.Context, link string) (Detail, error) {
	page, err := c.Get(ctx, link)
	if err != nil {
		return Detail{}, fmt.Errorf("load vacancy: %w", err)
	}
	doc, err := goquery.NewDocumentFromReader(strings.NewReader(page.Body))
	if err != nil {
		return Detail{}, fmt.Errorf("read vacancy: %w", err)
	}
	return ParseDetail(doc), nil
}
