// Package clients holds the gateway and the internal HTTP clients of the PaymentService.
package clients

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/ReilEgor/Vaca/services/PaymentService/internal/domain"
)

const requestTimeout = 10 * time.Second

// SandboxGateway imitates a provider such as Stripe or LiqPay: no money moves. A token containing
// "decline" is refused, which lets the failure paths be exercised end to end.
type SandboxGateway struct{}

func reference(prefix, key string) string {
	sum := sha256.Sum256([]byte(key))
	return prefix + hex.EncodeToString(sum[:8])
}

// Charge pretends to charge the card; the reference depends only on the idempotency key.
func (SandboxGateway) Charge(_ context.Context, token string, _ int64, _, key string) (string, error) {
	if strings.Contains(token, "decline") {
		return "", fmt.Errorf("%w: sandbox card", domain.ErrPaymentDeclined)
	}
	return reference("sandbox_ch_", key), nil
}

// Refund pretends to return the money.
func (SandboxGateway) Refund(_ context.Context, _ string, _ int64, key string) (string, error) {
	return reference("sandbox_re_", key), nil
}

type internalAPI struct {
	base  string
	token string
	http  *http.Client
}

func newAPI(base, token string) internalAPI {
	return internalAPI{base: strings.TrimRight(base, "/"), token: token, http: &http.Client{Timeout: requestTimeout}}
}

// post sends JSON and returns the status code.
func (a internalAPI) post(ctx context.Context, path string, payload any) (int, error) {
	body, err := json.Marshal(payload)
	if err != nil {
		return 0, fmt.Errorf("marshal: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.base+path, bytes.NewReader(body))
	if err != nil {
		return 0, fmt.Errorf("build request: %w", err)
	}
	req.Header.Set("X-Internal-Token", a.token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := a.http.Do(req)
	if err != nil {
		return 0, fmt.Errorf("call %s: %w", path, err)
	}
	if err = resp.Body.Close(); err != nil {
		slog.Debug("closing response body failed", slog.Any("error", err))
	}
	return resp.StatusCode, nil
}

// Accounts updates the tier in the UserService.
type Accounts struct{ api internalAPI }

// NewAccounts builds the client.
func NewAccounts(base, token string) *Accounts { return &Accounts{api: newAPI(base, token)} }

// SetPlan implements domain.Accounts. A deleted account counts as synced.
func (a *Accounts) SetPlan(ctx context.Context, userID, tier string, expiresAt *time.Time) error {
	status, err := a.api.post(ctx, "/internal/users/"+url.PathEscape(userID)+"/plan",
		map[string]any{"plan": tier, "expires_at": expiresAt})
	if err != nil {
		return err
	}
	if status != http.StatusNoContent && status != http.StatusNotFound {
		return fmt.Errorf("set plan: unexpected status %d", status)
	}
	return nil
}

// Reminders sends billing messages through the NotificationService.
type Reminders struct{ api internalAPI }

// NewReminders builds the client.
func NewReminders(base, token string) *Reminders { return &Reminders{api: newAPI(base, token)} }

// Notify implements domain.Reminders. A user without a linked chat (404) cannot be reminded.
func (r *Reminders) Notify(ctx context.Context, userID, key, title, body string) error {
	status, err := r.api.post(ctx, "/internal/notify", map[string]string{
		"user_id": userID, "type": "billing", "dedup_key": key, "title": title, "body": body,
	})
	if err != nil {
		return err
	}
	if status != http.StatusAccepted && status != http.StatusNotFound {
		return fmt.Errorf("notify: unexpected status %d", status)
	}
	return nil
}
