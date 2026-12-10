package clients

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strings"

	"github.com/ReilEgor/Vaca/services/NotificationService/internal/domain"
)

// Telegram sends messages through the Telegram Bot API.
type Telegram struct {
	base  string
	token string
	http  *http.Client
}

// NewTelegram builds the sender; base is https://api.telegram.org outside tests.
func NewTelegram(base, token string) *Telegram {
	return &Telegram{base: strings.TrimRight(base, "/"), token: token, http: &http.Client{Timeout: requestTimeout}}
}

// Send posts a text message. A client error other than 429 means the chat cannot be reached
// and is reported as domain.ErrPermanent.
func (t *Telegram) Send(ctx context.Context, chatID int64, text string) error {
	body, err := json.Marshal(map[string]any{
		"chat_id": chatID, "text": text, "disable_web_page_preview": true,
	})
	if err != nil {
		return fmt.Errorf("marshal message: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		t.base+"/bot"+t.token+"/sendMessage", bytes.NewReader(body))
	if err != nil {
		return errors.New("telegram: cannot build the request")
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := t.http.Do(req)
	if err != nil {
		// The URL holds the bot token, so only the underlying cause is kept.
		var urlErr *url.Error
		if errors.As(err, &urlErr) {
			err = urlErr.Err
		}
		return fmt.Errorf("telegram: %w", err)
	}
	defer closeBody(resp)

	switch {
	case resp.StatusCode == http.StatusOK:
		return nil
	case resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= http.StatusInternalServerError:
		return fmt.Errorf("telegram: temporary status %d", resp.StatusCode)
	default:
		return fmt.Errorf("%w: telegram status %d", domain.ErrPermanent, resp.StatusCode)
	}
}

// Username asks Telegram for the name of the bot, so that people can be given a link to it.
func (t *Telegram) Username(ctx context.Context) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, t.base+"/bot"+t.token+"/getMe", nil)
	if err != nil {
		return "", errors.New("telegram: cannot build the request")
	}
	resp, err := t.http.Do(req)
	if err != nil {
		// The URL holds the bot token, so only the underlying cause is kept.
		var urlErr *url.Error
		if errors.As(err, &urlErr) {
			err = urlErr.Err
		}
		return "", fmt.Errorf("telegram: %w", err)
	}
	defer closeBody(resp)

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("telegram: status %d", resp.StatusCode)
	}
	var answer struct {
		Result struct {
			Username string `json:"username"`
		} `json:"result"`
	}
	if err = json.NewDecoder(resp.Body).Decode(&answer); err != nil {
		return "", fmt.Errorf("telegram: read the answer: %w", err)
	}
	return answer.Result.Username, nil
}

// LogSender stands in for Telegram when no bot token is configured.
type LogSender struct{}

// Send writes the message to the log.
func (LogSender) Send(_ context.Context, chatID int64, text string) error {
	slog.Info("telegram is not configured, message logged",
		slog.Int64("chat_id", chatID), slog.String("text", text))
	return nil
}
