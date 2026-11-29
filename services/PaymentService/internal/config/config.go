// Package config reads the PaymentService settings from the environment.
package config

import "time"

// Config is the process configuration.
type Config struct {
	HTTPPort string `env:"HTTP_PORT"         envDefault:"8080"`
	DSN      string `env:"PAYMENT_DB_SOURCE" envDefault:"postgres://postgres:postgres@localhost:5432/postgres?sslmode=disable"`

	UserServiceURL         string `env:"USER_SERVICE_URL"         envDefault:"http://user-service:8080"`
	NotificationServiceURL string `env:"NOTIFICATION_SERVICE_URL" envDefault:"http://notification-service:8080"`
	InternalToken          string `env:"INTERNAL_TOKEN"`

	// SettingsKey encrypts the secrets the administrator stores; without it none can be saved.
	SettingsKey string `env:"SETTINGS_KEY"`

	KeycloakJWKSURL string `env:"KEYCLOAK_JWKS_URL" envDefault:"http://keycloak:8080/realms/vaca_realm/protocol/openid-connect/certs"`
	KeycloakIssuer  string `env:"KEYCLOAK_ISSUER"`

	// SiteURL is where the customer returns from the payment page.
	SiteURL string `env:"SITE_URL" envDefault:"http://localhost:5173"`
	// PublicAPIURL is the address LiqPay can reach to send callbacks. Without it the state of a payment
	// is asked for instead.
	PublicAPIURL string `env:"PUBLIC_API_URL"`
	LiqPayURL    string `env:"LIQPAY_URL"     envDefault:"https://www.liqpay.ua"`

	// JobInterval is how often renewals, reminders and plan syncs run.
	JobInterval time.Duration `env:"BILLING_JOB_INTERVAL" envDefault:"1m"`
}
