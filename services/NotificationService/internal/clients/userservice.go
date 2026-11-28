// Package clients holds the HTTP clients of the NotificationService.
package clients

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/ReilEgor/Vaca/services/NotificationService/internal/domain"
)

const requestTimeout = 10 * time.Second

// UserService calls the internal API of the UserService.
type UserService struct {
	base  string
	token string
	http  *http.Client
}

// NewUserService builds the client; token is the shared secret of the internal routes.
func NewUserService(base, token string) *UserService {
	return &UserService{base: strings.TrimRight(base, "/"), token: token, http: &http.Client{Timeout: requestTimeout}}
}

func (u *UserService) do(ctx context.Context, method, path string, body []byte) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, u.base+path, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("build request: %w", err)
	}
	req.Header.Set("X-Internal-Token", u.token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := u.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("call user service: %w", err)
	}
	return resp, nil
}

func closeBody(resp *http.Response) {
	if err := resp.Body.Close(); err != nil {
		slog.Debug("closing response body failed", slog.Any("error", err))
	}
}

// Recipients returns the users with a linked chat.
func (u *UserService) Recipients(ctx context.Context) ([]domain.Recipient, error) {
	resp, err := u.do(ctx, http.MethodGet, "/internal/recipients", nil)
	if err != nil {
		return nil, err
	}
	defer closeBody(resp)
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("recipients: unexpected status %d", resp.StatusCode)
	}
	var out struct {
		Items []domain.Recipient `json:"items"`
	}
	if err = json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, fmt.Errorf("decode recipients: %w", err)
	}
	return out.Items, nil
}

// LinkTelegram exchanges a verification code for a binding of the chat; domain.ErrInvalidInput means a bad code.
func (u *UserService) LinkTelegram(ctx context.Context, code string, chatID int64) error {
	body := []byte(`{"code":` + strconv.Quote(code) + `,"chat_id":` + strconv.FormatInt(chatID, 10) + `}`)
	resp, err := u.do(ctx, http.MethodPost, "/internal/telegram/link", body)
	if err != nil {
		return err
	}
	defer closeBody(resp)
	switch resp.StatusCode {
	case http.StatusNoContent:
		return nil
	case http.StatusBadRequest:
		return domain.ErrInvalidInput
	default:
		return fmt.Errorf("link telegram: unexpected status %d", resp.StatusCode)
	}
}
