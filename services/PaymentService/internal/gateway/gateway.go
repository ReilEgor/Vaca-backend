// Package gateway holds the administrator's settings of the payment gateway (ТЗ 4.1.6.3).
package gateway

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/ReilEgor/Vaca/dbkit"

	"github.com/ReilEgor/Vaca/services/PaymentService/internal/domain"
)

// Providers: in the sandbox no money moves; LiqPay takes the payments on its own page.
const (
	Sandbox = domain.ProviderSandbox
	LiqPay  = domain.ProviderLiqPay
)

const maxField = 200

// ErrDisabled means the administrator has turned the payments off.
var ErrDisabled = errors.New("payments are turned off by the administrator")

// Settings of the gateway. The secret key is write-only: it is stored encrypted and never returned.
type Settings struct {
	Provider   string `json:"provider"`
	Enabled    bool   `json:"enabled"`
	MerchantID string `json:"merchant_id"`
	SecretKey  string `json:"secret_key,omitempty"`
	SecretSet  bool   `json:"secret_set"`
}

// Stored is the persisted form of the settings.
type Stored struct {
	Provider   string
	Enabled    bool
	MerchantID string
	Secret     []byte
}

// Repository keeps the settings.
type Repository interface {
	GatewaySettings(ctx context.Context) (Stored, error)
	SaveGatewaySettings(ctx context.Context, s Stored) error
}

// Manager reads and changes the settings and applies them to the payments.
type Manager struct {
	repo    Repository
	secrets *dbkit.Secrets
}

// NewManager builds the manager.
func NewManager(repo Repository, secrets *dbkit.Secrets) *Manager {
	return &Manager{repo: repo, secrets: secrets}
}

// Get returns the settings without the secret.
func (m *Manager) Get(ctx context.Context) (Settings, error) {
	s, err := m.repo.GatewaySettings(ctx)
	if err != nil {
		return Settings{}, fmt.Errorf("read gateway settings: %w", err)
	}
	return Settings{
		Provider:   s.Provider,
		Enabled:    s.Enabled,
		MerchantID: s.MerchantID,
		SecretSet:  len(s.Secret) > 0,
	}, nil
}

// Save stores the settings; an empty secret keeps the stored one.
func (m *Manager) Save(ctx context.Context, in Settings) error {
	switch {
	case in.Provider != Sandbox && in.Provider != LiqPay:
		return fmt.Errorf("%w: the provider must be %q or %q", domain.ErrInvalidInput, Sandbox, LiqPay)
	case utf8.RuneCountInString(in.MerchantID) > maxField || utf8.RuneCountInString(in.SecretKey) > maxField:
		return fmt.Errorf("%w: a value is too long", domain.ErrInvalidInput)
	}
	stored, err := m.repo.GatewaySettings(ctx)
	if err != nil {
		return fmt.Errorf("read gateway settings: %w", err)
	}
	stored.Provider, stored.Enabled, stored.MerchantID = in.Provider, in.Enabled, strings.TrimSpace(in.MerchantID)
	if in.SecretKey != "" {
		stored.Secret, err = m.secrets.Seal(in.SecretKey)
		if errors.Is(err, dbkit.ErrNoSecretKey) {
			return fmt.Errorf("%w: %w", domain.ErrInvalidInput, err)
		}
		if err != nil {
			return fmt.Errorf("encrypt the secret: %w", err)
		}
	}
	if stored.Provider == LiqPay && (stored.MerchantID == "" || len(stored.Secret) == 0) {
		return fmt.Errorf("%w: LiqPay needs the public and the private key", domain.ErrInvalidInput)
	}
	if err := m.repo.SaveGatewaySettings(ctx, stored); err != nil {
		return fmt.Errorf("save gateway settings: %w", err)
	}
	return nil
}

// Mode reports whether LiqPay is selected and whether payments are accepted.
func (m *Manager) Mode(ctx context.Context) (bool, bool, error) {
	s, err := m.Get(ctx)
	if err != nil {
		return false, false, err
	}
	return s.Provider == LiqPay, s.Enabled, nil
}

// Credentials returns the public and the private key of the merchant. They stay available after the
// provider is changed, so that earlier payments can still be refunded.
func (m *Manager) Credentials(ctx context.Context) (string, string, error) {
	s, err := m.repo.GatewaySettings(ctx)
	if err != nil {
		return "", "", fmt.Errorf("read gateway settings: %w", err)
	}
	if s.MerchantID == "" || len(s.Secret) == 0 {
		return "", "", errors.New("the keys of the payment gateway are not set")
	}
	private, err := m.secrets.Open(s.Secret)
	if err != nil {
		return "", "", fmt.Errorf("decrypt the secret: %w", err)
	}
	return s.MerchantID, private, nil
}

// Router sends each payment to the provider that owns the card or took the money.
type Router struct {
	Sandbox domain.Gateway
	LiqPay  domain.Gateway
}

// Charge implements domain.Gateway.
func (r Router) Charge(
	ctx context.Context, token string, amountCents int64, currency, idempotencyKey string,
) (string, error) {
	target := r.Sandbox
	if strings.HasPrefix(token, domain.LiqPayTokenPrefix) {
		target = r.LiqPay
	}
	ref, err := target.Charge(ctx, token, amountCents, currency, idempotencyKey)
	if err != nil {
		return "", fmt.Errorf("charge: %w", err)
	}
	return ref, nil
}

// Refund implements domain.Gateway.
func (r Router) Refund(ctx context.Context, ref string, amountCents int64, idempotencyKey string) (string, error) {
	target := r.Sandbox
	if strings.HasPrefix(ref, "lp_") {
		target = r.LiqPay
	}
	back, err := target.Refund(ctx, ref, amountCents, idempotencyKey)
	if err != nil {
		return "", fmt.Errorf("refund: %w", err)
	}
	return back, nil
}

// Guard stops new charges while the payments are off. Refunds always go through: money owed to a
// user must not depend on the shop being open.
type Guard struct {
	domain.Gateway

	Settings *Manager
}

// Charge implements domain.Gateway.
func (g Guard) Charge(
	ctx context.Context, token string, amountCents int64, currency, idempotencyKey string,
) (string, error) {
	s, err := g.Settings.Get(ctx)
	if err != nil {
		return "", err
	}
	if !s.Enabled {
		return "", ErrDisabled
	}
	ref, err := g.Gateway.Charge(ctx, token, amountCents, currency, idempotencyKey)
	if err != nil {
		return "", fmt.Errorf("charge: %w", err)
	}
	return ref, nil
}
