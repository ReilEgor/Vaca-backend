// Package config reads the NotificationService settings from the environment.
package config

import "time"

// Config is the process configuration.
type Config struct {
	HTTPPort  string `env:"HTTP_PORT"              envDefault:"8080"`
	DSN       string `env:"NOTIFICATION_DB_SOURCE" envDefault:"postgres://postgres:postgres@localhost:5432/postgres?sslmode=disable"`
	RabbitURL string `env:"RABBIT_URL"             envDefault:"amqp://guest:guest@localhost:5672/"`
	Queue     string `env:"NOTIFICATION_QUEUE"     envDefault:"notification_queue"`

	UserServiceURL string `env:"USER_SERVICE_URL" envDefault:"http://user-service:8080"`
	// InternalToken is shared with the UserService and protects /internal routes.
	InternalToken string `env:"INTERNAL_TOKEN"`

	KeycloakJWKSURL string `env:"KEYCLOAK_JWKS_URL" envDefault:"http://keycloak:8080/realms/vaca_realm/protocol/openid-connect/certs"`
	KeycloakIssuer  string `env:"KEYCLOAK_ISSUER"`

	// TelegramToken is the bot token; without it messages are only written to the log.
	TelegramToken         string `env:"TELEGRAM_BOT_TOKEN"`
	TelegramAPIURL        string `env:"TELEGRAM_API_URL"        envDefault:"https://api.telegram.org"`
	TelegramWebhookSecret string `env:"TELEGRAM_WEBHOOK_SECRET"`
	// TelegramPolling asks Telegram for messages instead of waiting for the webhook, for a machine it cannot reach.
	TelegramPolling bool `env:"TELEGRAM_POLLING"`

	// SettingsKey encrypts the secrets the administrator stores; without it none can be saved.
	SettingsKey string `env:"SETTINGS_KEY"`
	// MonitorTargets is "name=url,..." of the services whose failures the administrators are told about.
	MonitorTargets  string        `env:"MONITOR_TARGETS"`
	MonitorInterval time.Duration `env:"MONITOR_INTERVAL" envDefault:"30s"`

	PerUserHourlyLimit int           `env:"NOTIFY_HOURLY_LIMIT" envDefault:"10"`
	MaxAttempts        int           `env:"NOTIFY_MAX_ATTEMPTS" envDefault:"5"`
	RetryBase          time.Duration `env:"NOTIFY_RETRY_BASE"   envDefault:"1m"`
	DispatchInterval   time.Duration `env:"NOTIFY_INTERVAL"     envDefault:"10s"`
	DigestSize         int           `env:"NOTIFY_DIGEST_SIZE"  envDefault:"10"`
	BatchSize          int           `env:"NOTIFY_BATCH_SIZE"   envDefault:"100"`
	Lease              time.Duration `env:"NOTIFY_LEASE"        envDefault:"2m"`
}
