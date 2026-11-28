package rabbitmq

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"

	outPkg "github.com/ReilEgor/Vaca/pkg"
	amqp "github.com/rabbitmq/amqp091-go"
)

type PublisherQueueName string
type Publisher struct {
	ch     *amqp.Channel
	queue  PublisherQueueName
	logger *slog.Logger
}

func NewPublisher(ch *amqp.Channel, queue PublisherQueueName) *Publisher {
	return &Publisher{ch: ch, queue: queue, logger: slog.With(slog.String("component", "publisher"))}
}
func (p *Publisher) PublishResults(ctx context.Context, vacancy outPkg.ScrapeResult) error {
	_, err := p.ch.QueueDeclare(
		string(p.queue),
		true,
		false,
		false,
		false,
		nil,
	)
	body, err := json.Marshal(vacancy)
	if err != nil {
		p.logger.Error("failed to marshal site",
			slog.Any("error", err),
		)
		return fmt.Errorf("marshal site error: %w", err)
	}

	return p.ch.PublishWithContext(ctx,
		"",
		string(p.queue),
		false,
		false,
		amqp.Publishing{
			DeliveryMode: amqp.Persistent,
			ContentType:  "application/json",
			Body:         body,
		})
}

// PublishRun sends a journal entry of the run.
func (p *Publisher) PublishRun(ctx context.Context, run outPkg.ScrapeRun) error {
	if _, err := p.ch.QueueDeclare(outPkg.RabbitMQRunQueue, true, false, false, false, nil); err != nil {
		return fmt.Errorf("declare run queue: %w", err)
	}
	body, err := json.Marshal(run)
	if err != nil {
		return fmt.Errorf("marshal run: %w", err)
	}
	err = p.ch.PublishWithContext(ctx, "", outPkg.RabbitMQRunQueue, false, false, amqp.Publishing{
		DeliveryMode: amqp.Persistent, ContentType: "application/json", Body: body,
	})
	if err != nil {
		return fmt.Errorf("publish run: %w", err)
	}
	return nil
}
