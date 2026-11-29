// Package channels holds the administrator's settings of the delivery channels (ТЗ 4.1.5.3).
package channels

import (
	"context"
	"errors"
	"fmt"
	"regexp"

	"github.com/ReilEgor/Vaca/dbkit"

	"github.com/ReilEgor/Vaca/services/NotificationService/internal/domain"
)

const (
	maxPerHour  = 1000
	maxAttempts = 20
)

var tokenPattern = regexp.MustCompile(`^[0-9]{3,20}:[A-Za-z0-9_-]{20,100}$`)

// Settings of the Telegram channel and of the delivery. The bot token is write-only.
type Settings struct {
	TelegramEnabled bool `json:"telegram_enabled"`
	// PerUserHourlyLimit and MaxAttempts of zero keep the values of the environment.
	PerUserHourlyLimit int    `json:"per_user_hourly_limit"`
	MaxAttempts        int    `json:"max_attempts"`
	TelegramToken      string `json:"telegram_token,omitempty"`
	// TokenSource says where the used token comes from: "settings", "environment" or "" when there is none.
	TokenSource string `json:"token_source"`
}

// Stored is the persisted form of the settings.
type Stored struct {
	TelegramEnabled    bool
	PerUserHourlyLimit int
	MaxAttempts        int
	Token              []byte
}

// Repository keeps the settings.
type Repository interface {
	ChannelSettings(ctx context.Context) (Stored, error)
	SaveChannelSettings(ctx context.Context, s Stored) error
}

// Manager reads and changes the settings, and sends through the channel as they say.
type Manager struct {
	repo     Repository
	secrets  *dbkit.Secrets
	envToken string
	// connect builds the sender of a token.
	connect func(token string) domain.Sender
	// offline stands in when there is no token at all.
	offline domain.Sender
}

// NewManager builds the manager; a token saved by the administrator takes the place of envToken.
func NewManager(
	repo Repository, secrets *dbkit.Secrets, envToken string,
	connect func(token string) domain.Sender, offline domain.Sender,
) *Manager {
	return &Manager{repo: repo, secrets: secrets, envToken: envToken, connect: connect, offline: offline}
}

func (m *Manager) load(ctx context.Context) (Stored, error) {
	s, err := m.repo.ChannelSettings(ctx)
	if err != nil {
		return s, fmt.Errorf("read channel settings: %w", err)
	}
	return s, nil
}

// token returns the used bot token and where it comes from.
func (m *Manager) token(s Stored) (token, source string, err error) {
	if len(s.Token) > 0 {
		token, err = m.secrets.Open(s.Token)
		if err != nil {
			return "", "", fmt.Errorf("read the bot token: %w", err)
		}
		return token, "settings", nil
	}
	if m.envToken != "" {
		return m.envToken, "environment", nil
	}
	return "", "", nil
}

// Get returns the settings without the token.
func (m *Manager) Get(ctx context.Context) (Settings, error) {
	s, err := m.load(ctx)
	if err != nil {
		return Settings{}, err
	}
	_, source, err := m.token(s)
	if err != nil {
		return Settings{}, err
	}
	return Settings{
		TelegramEnabled: s.TelegramEnabled, PerUserHourlyLimit: s.PerUserHourlyLimit,
		MaxAttempts: s.MaxAttempts, TokenSource: source,
	}, nil
}

// Save stores the settings; an empty token keeps the stored one.
func (m *Manager) Save(ctx context.Context, in Settings) error {
	switch {
	case in.PerUserHourlyLimit < 0 || in.PerUserHourlyLimit > maxPerHour:
		return fmt.Errorf("%w: the hourly limit must be from 0 to %d", domain.ErrInvalidInput, maxPerHour)
	case in.MaxAttempts < 0 || in.MaxAttempts > maxAttempts:
		return fmt.Errorf("%w: the attempts must be from 0 to %d", domain.ErrInvalidInput, maxAttempts)
	case in.TelegramToken != "" && !tokenPattern.MatchString(in.TelegramToken):
		return fmt.Errorf("%w: this does not look like a bot token", domain.ErrInvalidInput)
	}
	s, err := m.load(ctx)
	if err != nil {
		return err
	}
	s.TelegramEnabled, s.PerUserHourlyLimit, s.MaxAttempts = in.TelegramEnabled, in.PerUserHourlyLimit, in.MaxAttempts
	if in.TelegramToken != "" {
		s.Token, err = m.secrets.Seal(in.TelegramToken)
		if errors.Is(err, dbkit.ErrNoSecretKey) {
			return fmt.Errorf("%w: %w", domain.ErrInvalidInput, err)
		}
		if err != nil {
			return fmt.Errorf("encrypt the token: %w", err)
		}
	}
	if err := m.repo.SaveChannelSettings(ctx, s); err != nil {
		return fmt.Errorf("save channel settings: %w", err)
	}
	return nil
}

// BotToken returns the used token, or an empty string while the channel is off or has none.
func (m *Manager) BotToken(ctx context.Context) (string, error) {
	s, err := m.load(ctx)
	if err != nil || !s.TelegramEnabled {
		return "", err
	}
	token, _, err := m.token(s)
	return token, err
}

// Send implements domain.Sender. A disabled channel keeps the message for later.
func (m *Manager) Send(ctx context.Context, chatID int64, text string) error {
	s, err := m.load(ctx)
	if err != nil {
		return err
	}
	if !s.TelegramEnabled {
		return domain.ErrChannelDisabled
	}
	token, _, err := m.token(s)
	if err != nil {
		return err
	}
	sender := m.offline
	if token != "" {
		sender = m.connect(token)
	}
	if err := sender.Send(ctx, chatID, text); err != nil {
		return fmt.Errorf("send: %w", err)
	}
	return nil
}

// Limits returns the delivery limits, falling back to the given ones.
func (m *Manager) Limits(ctx context.Context, perHour, attempts int) (int, int) {
	s, err := m.load(ctx)
	if err != nil {
		return perHour, attempts
	}
	if s.PerUserHourlyLimit > 0 {
		perHour = s.PerUserHourlyLimit
	}
	if s.MaxAttempts > 0 {
		attempts = s.MaxAttempts
	}
	return perHour, attempts
}
