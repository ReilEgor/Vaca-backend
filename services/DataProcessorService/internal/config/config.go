package config

import "time"

// Catalog configures the HTTP API and the vacancy maintenance.
type Catalog struct {
	// UAHPerUSD and EURToUSD are static; a live rate source is not connected.
	UAHPerUSD float64 `env:"UAH_PER_USD" envDefault:"41.5"`
	EURToUSD  float64 `env:"EUR_TO_USD"  envDefault:"1.08"`
	// ArchiveAfter is how long a vacancy may stay unseen before it is archived.
	ArchiveAfter    time.Duration `env:"ARCHIVE_AFTER"     envDefault:"720h"`
	KeycloakJWKSURL string        `env:"KEYCLOAK_JWKS_URL" envDefault:"http://keycloak:8080/realms/vaca_realm/protocol/openid-connect/certs"`
	KeycloakIssuer  string        `env:"KEYCLOAK_ISSUER"`
	// UserServiceURL and InternalToken record the changes the staff makes.
	UserServiceURL string `env:"USER_SERVICE_URL"`
	InternalToken  string `env:"INTERNAL_TOKEN"`
}

type (
	StateClientAddr     string
	SearchClientAddr    string
	RabbitURL           string
	SubscriberQueueName string
	PublisherQueueName  string
)

type Config struct {
	// REDIS
	RedisHost            string `env:"REDIS_HOST" envDefault:"localhost"`
	RedisPort            string `env:"REDIS_PORT" envDefault:"6379"`
	RedisPassword        string `env:"REDIS_PASSWORD" envDefault:""`
	DSN                  string `env:"DB_SOURCE" envDefault:"postgres://postgres:postgres@localhost:5432/postgres?sslmode=disable"`
	RabbitURL            string `env:"RABBIT_URL" envDefault:"amqp://guest:guest@localhost:5672/"`
	StateServiceAddress  string `env:"STATE_SERVICE_ADDRESS" envDefault:"http://localhost"`
	SearchServiceAddress string `env:"SEARCH_SERVICE_ADDRESS" envDefault:"http://localhost"`
	SubscriberQueueName  string `env:"SUBSCRIBER_QUEUE" envDefault:"vacancy_result_queue"`
	PublisherQueueName   string `env:"NOTIFICATION_QUEUE" envDefault:"notification_queue"`
}
