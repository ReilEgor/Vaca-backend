package bot

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	// longPoll is how long Telegram holds a request open while there is nothing to deliver.
	longPoll   = 25 * time.Second
	retryPause = 5 * time.Second
)

// Poller asks Telegram for the messages instead of waiting for a webhook. It suits a machine Telegram
// cannot reach, such as a developer's computer. A bot with a registered webhook refuses to be polled.
type Poller struct {
	base string
	// token returns the current bot token, which an administrator can change at any time; empty means none.
	token  func(ctx context.Context) (string, error)
	handle func(ctx context.Context, u Update) error
	http   *http.Client
	pause  time.Duration
	offset int64
}

// NewPoller builds a poller; base is https://api.telegram.org outside tests.
func NewPoller(
	base string,
	token func(ctx context.Context) (string, error),
	handle func(ctx context.Context, u Update) error,
) *Poller {
	return &Poller{
		base: strings.TrimRight(base, "/"), token: token, handle: handle,
		http: &http.Client{Timeout: longPoll + 10*time.Second}, pause: retryPause,
	}
}

// Run polls until the context is canceled.
func (p *Poller) Run(ctx context.Context) {
	for ctx.Err() == nil {
		err := p.once(ctx)
		if err == nil || ctx.Err() != nil {
			continue
		}
		slog.Warn("polling telegram failed", slog.Any("error", err))
		select {
		case <-ctx.Done():
		case <-time.After(p.pause):
		}
	}
}

var errNoToken = errors.New("there is no bot token yet")

// once asks for the waiting updates and handles them in order. An update is confirmed to Telegram, by
// asking for the ones after it, only when it was handled.
func (p *Poller) once(ctx context.Context) error {
	token, err := p.token(ctx)
	if err != nil {
		return fmt.Errorf("read the token: %w", err)
	}
	if token == "" {
		return errNoToken
	}
	updates, err := p.updates(ctx, token)
	if err != nil {
		return err
	}
	for _, u := range updates {
		if err := p.handle(ctx, u); err != nil {
			return fmt.Errorf("handle update: %w", err)
		}
		p.offset = u.ID + 1
	}
	return nil
}

func (p *Poller) updates(ctx context.Context, token string) (updates []Update, err error) {
	query := url.Values{
		"timeout":         {strconv.Itoa(int(longPoll.Seconds()))},
		"offset":          {strconv.FormatInt(p.offset, 10)},
		"allowed_updates": {`["message"]`},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		p.base+"/bot"+token+"/getUpdates?"+query.Encode(), nil)
	if err != nil {
		return nil, errors.New("cannot build the request")
	}
	res, err := p.http.Do(req)
	if err != nil {
		// The URL holds the bot token, so only the underlying cause is kept.
		var urlErr *url.Error
		if errors.As(err, &urlErr) {
			err = urlErr.Err
		}
		return nil, fmt.Errorf("get updates: %w", err)
	}
	defer func() {
		if closeErr := res.Body.Close(); closeErr != nil && err == nil {
			err = fmt.Errorf("close answer: %w", closeErr)
		}
	}()
	if res.StatusCode != http.StatusOK {
		// 401 is a wrong token, 409 a registered webhook or a second poller of the same bot.
		return nil, fmt.Errorf("get updates: telegram answered %d", res.StatusCode)
	}
	var answer struct {
		Result []Update `json:"result"`
	}
	if err := json.NewDecoder(res.Body).Decode(&answer); err != nil {
		return nil, fmt.Errorf("read updates: %w", err)
	}
	return answer.Result, nil
}
