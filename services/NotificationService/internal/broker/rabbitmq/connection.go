// Package rabbitmq consumes the notification queue.
package rabbitmq

import (
	"fmt"
	"log/slog"
	"net/url"

	amqp "github.com/rabbitmq/amqp091-go"
)

// URL is the AMQP connection string.
type URL string

// NewRabbitMQConn dials the broker and returns the connection with its cleanup function.
func NewRabbitMQConn(url URL) (*amqp.Connection, func(), error) {
	logger := slog.With(slog.String("component", "rabbitmqConnector"))
	connection, err := amqp.Dial(string(url))
	if err != nil {
		logger.Error("failed to connect to rabbitmq",
			slog.Any("error", err),
			slog.String("url", maskRabbitURL(string(url))),
		)
		return nil, func() { /* nothing to close */ }, fmt.Errorf("dial rabbitmq: %w", err)
	}

	logger.Info("successful connection to RabbitMQ",
		slog.String("component", "rabbitmq"),
		slog.String("url", maskRabbitURL(string(url))))
	cleanup := func() {
		logger.Info("closing RabbitMQ connection")
		if err := connection.Close(); err != nil {
			logger.Error("failed to close RabbitMQ connection",
				slog.String("component", "rabbitmq"),
				slog.Any("error", err))
		}
	}
	return connection, cleanup, nil
}

// NewRabbitMQChannel opens a channel and returns it with its cleanup function.
func NewRabbitMQChannel(conn *amqp.Connection) (*amqp.Channel, func(), error) {
	logger := slog.With(slog.String("component", "rabbitmqChannel"))
	ch, err := conn.Channel()
	if err != nil {
		logger.Error("failed to open rabbitmq channel", slog.Any("error", err))
		return nil, func() { /* nothing to close */ }, fmt.Errorf("open channel: %w", err)
	}

	logger.Debug("rabbitmq channel opened")

	cleanup := func() {
		logger.Debug("closing rabbitmq channel")
		if err := ch.Close(); err != nil {
			logger.Error("failed to close rabbitmq channel", slog.Any("error", err))
		}
	}
	return ch, cleanup, nil
}

func maskRabbitURL(rawURL string) string {
	if rawURL == "" {
		return ""
	}

	u, err := url.Parse(rawURL)
	if err != nil {
		return "invalid-rabbit-url"
	}

	return u.Redacted()
}
