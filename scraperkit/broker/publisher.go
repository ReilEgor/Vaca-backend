// Package broker connects a scraper to RabbitMQ.
package broker

import (
	"context"
	"encoding/json"
	"fmt"

	outPkg "github.com/ReilEgor/Vaca/pkg"
	amqp "github.com/rabbitmq/amqp091-go"
)

// Publisher sends the results and the journal of the runs.
type Publisher struct {
	ch    *amqp.Channel
	queue string
}

// NewPublisher publishes the results to the given queue.
func NewPublisher(ch *amqp.Channel, resultQueue string) *Publisher {
	return &Publisher{ch: ch, queue: resultQueue}
}

// PublishResults sends the found vacancies.
func (p *Publisher) PublishResults(ctx context.Context, result outPkg.ScrapeResult) error {
	return p.publish(ctx, p.queue, result)
}

// PublishRun sends a journal entry of the run.
func (p *Publisher) PublishRun(ctx context.Context, run outPkg.ScrapeRun) error {
	return p.publish(ctx, outPkg.RabbitMQRunQueue, run)
}

func (p *Publisher) publish(ctx context.Context, queue string, message any) error {
	if _, err := p.ch.QueueDeclare(queue, true, false, false, false, nil); err != nil {
		return fmt.Errorf("declare queue %s: %w", queue, err)
	}
	body, err := json.Marshal(message)
	if err != nil {
		return fmt.Errorf("marshal message for %s: %w", queue, err)
	}
	err = p.ch.PublishWithContext(ctx, "", queue, false, false, amqp.Publishing{
		DeliveryMode: amqp.Persistent, ContentType: "application/json", Body: body,
	})
	if err != nil {
		return fmt.Errorf("publish to %s: %w", queue, err)
	}
	return nil
}
