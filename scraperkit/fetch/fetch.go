// Package fetch requests the pages of one source politely: one at a time, with pauses and retries.
package fetch

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strings"
	"time"
)

const (
	userAgent      = "Mozilla/5.0 (compatible; VacaScraper/1.0)"
	maxAttempts    = 3
	requestTimeout = 20 * time.Second
	maxBody        = 8 << 20
)

var (
	// ErrForeignHost protects against following a link that leaves the source.
	ErrForeignHost = errors.New("the link points outside the source")
	// ErrPaused means the source has failed too often and is left alone for a while.
	ErrPaused = errors.New("the source is paused")
)

// Observer learns about every request; Allow stops the traffic to a failing source.
type Observer interface {
	Allow() bool
	Request()
	Outcome(failed bool)
}

// Options tune the client; zero delays mean no delay.
type Options struct {
	BaseURL    string
	PageDelay  time.Duration
	RetryDelay time.Duration
}

// Page is a received answer.
type Page struct {
	Body string
	// URL is the address the answer came from, which differs from the requested one after a redirect.
	URL *url.URL
}

// Client serves one run, because cookies belong to a visit.
type Client struct {
	base     *url.URL
	http     *http.Client
	options  Options
	observer Observer
	last     time.Time
}

// New builds a client for one run.
func New(options Options, observer Observer) (*Client, error) {
	base, err := url.Parse(options.BaseURL)
	if err != nil {
		return nil, fmt.Errorf("base url: %w", err)
	}
	jar, err := cookiejar.New(nil)
	if err != nil {
		return nil, fmt.Errorf("cookie jar: %w", err)
	}
	return &Client{
		base: base, options: options, observer: observer,
		http: &http.Client{Timeout: requestTimeout, Jar: jar},
	}, nil
}

// URL builds an address of the source.
func (c *Client) URL(path ...string) *url.URL {
	return c.base.JoinPath(path...)
}

// Resolve makes a link of the source absolute and drops tracking parameters.
func (c *Client) Resolve(link string, keepQuery bool) (string, error) {
	u, err := c.base.Parse(link)
	if err != nil {
		return "", fmt.Errorf("parse link: %w", err)
	}
	if u.Host != c.base.Host || u.Scheme != c.base.Scheme {
		return "", fmt.Errorf("%w: %s", ErrForeignHost, link)
	}
	u.Fragment = ""
	if !keepQuery {
		u.RawQuery = ""
	}
	return u.String(), nil
}

// Get requests a page.
func (c *Client) Get(ctx context.Context, link string) (Page, error) {
	return c.Do(ctx, http.MethodGet, link, nil, nil)
}

// Do logs every request, retries temporary failures and reports the outcomes.
func (c *Client) Do(
	ctx context.Context,
	method, link string,
	headers map[string]string,
	body []byte,
) (Page, error) {
	var lastErr error
	for attempt := range maxAttempts {
		if !c.observer.Allow() {
			return Page{}, errors.Join(ErrPaused, lastErr)
		}
		wait := c.options.PageDelay - time.Since(c.last)
		if attempt > 0 {
			wait = c.options.RetryDelay << (attempt - 1)
		}
		if err := sleep(ctx, wait); err != nil {
			return Page{}, err
		}
		slog.Info("external request", slog.String("method", method), slog.String("url", link))
		c.observer.Request()
		page, temporary, err := c.once(ctx, method, link, headers, body)
		c.last = time.Now()
		c.observer.Outcome(err != nil)
		if err == nil {
			return page, nil
		}
		slog.Warn("external request failed", slog.String("url", link), slog.Any("error", err))
		lastErr = err
		if !temporary {
			break
		}
	}
	return Page{}, lastErr
}

func (c *Client) once(ctx context.Context, method, link string, headers map[string]string, body []byte) (
	page Page, temporary bool, err error,
) {
	req, err := http.NewRequestWithContext(ctx, method, link, strings.NewReader(string(body)))
	if err != nil {
		return Page{}, false, fmt.Errorf("build request: %w", err)
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept-Language", "uk,en;q=0.8")
	for key, value := range headers {
		req.Header.Set(key, value)
	}
	res, err := c.http.Do(req)
	if err != nil {
		return Page{}, true, fmt.Errorf("request: %w", err)
	}
	defer func() {
		if closeErr := res.Body.Close(); closeErr != nil {
			slog.Debug("closing the response failed", slog.Any("error", closeErr))
		}
	}()
	slog.Info("external response", slog.String("url", link), slog.Int("status", res.StatusCode))
	if res.StatusCode != http.StatusOK {
		temporary = res.StatusCode == http.StatusTooManyRequests || res.StatusCode >= http.StatusInternalServerError
		return Page{}, temporary, fmt.Errorf("status %d", res.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, maxBody))
	if err != nil {
		return Page{}, true, fmt.Errorf("read response: %w", err)
	}
	return Page{Body: string(data), URL: res.Request.URL}, false, nil
}

func sleep(ctx context.Context, d time.Duration) error {
	if d > 0 {
		select {
		case <-ctx.Done():
		case <-time.After(d):
		}
	}
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("waiting for the next request: %w", err)
	}
	return nil
}
