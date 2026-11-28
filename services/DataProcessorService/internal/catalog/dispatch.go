package catalog

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"

	"github.com/google/uuid"

	outPkg "github.com/ReilEgor/Vaca/pkg"
	amqp "github.com/rabbitmq/amqp091-go"
)

// scraperQueues are the sources a manual run reads and the queues their scrapers listen on.
var scraperQueues = []struct{ source, queue string }{
	{source: "dou.ua", queue: "dou_tasks"},
	{source: "djinni.co", queue: "djinni_tasks"},
}

// Dispatcher sends a scrape task to the scrapers.
type Dispatcher interface {
	Dispatch(ctx context.Context, keywords []string) (uuid.UUID, error)
}

// QueueDispatcher publishes tasks to the exchange the scrapers are bound to.
type QueueDispatcher struct {
	conn *amqp.Connection
}

// NewQueueDispatcher uses the connection and opens a channel per task.
func NewQueueDispatcher(conn *amqp.Connection) *QueueDispatcher {
	return &QueueDispatcher{conn: conn}
}

// Dispatch queues a run of every source under one task. The queues are declared here too, so a task
// waits for a scraper that is down.
func (d *QueueDispatcher) Dispatch(ctx context.Context, keywords []string) (id uuid.UUID, err error) {
	ch, err := d.conn.Channel()
	if err != nil {
		return uuid.Nil, fmt.Errorf("open channel: %w", err)
	}
	defer func() {
		if closeErr := ch.Close(); closeErr != nil && !errors.Is(closeErr, amqp.ErrClosed) {
			slog.Warn("closing the task channel failed", slog.Any("error", closeErr))
		}
	}()

	if err = ch.ExchangeDeclare(outPkg.RabbitMQExchangeName, "direct", true, false, false, false, nil); err != nil {
		return uuid.Nil, fmt.Errorf("declare exchange: %w", err)
	}
	id = uuid.New()
	for _, s := range scraperQueues {
		if err = publishTask(
			ctx,
			ch,
			s.queue,
			outPkg.ScrapeTask{ID: id, Keyword: keywords, Source: s.source},
		); err != nil {
			return uuid.Nil, fmt.Errorf("task for %s: %w", s.source, err)
		}
	}
	return id, nil
}

func publishTask(ctx context.Context, ch *amqp.Channel, queue string, task outPkg.ScrapeTask) error {
	routingKey := "scraper." + task.Source
	if _, err := ch.QueueDeclare(queue, true, false, false, false, nil); err != nil {
		return fmt.Errorf("declare task queue: %w", err)
	}
	if err := ch.QueueBind(queue, routingKey, outPkg.RabbitMQExchangeName, false, nil); err != nil {
		return fmt.Errorf("bind task queue: %w", err)
	}
	body, err := json.Marshal(task)
	if err != nil {
		return fmt.Errorf("marshal task: %w", err)
	}
	err = ch.PublishWithContext(ctx, outPkg.RabbitMQExchangeName, routingKey, false, false, amqp.Publishing{
		DeliveryMode: amqp.Persistent, ContentType: "application/json", Body: body,
	})
	if err != nil {
		return fmt.Errorf("publish task: %w", err)
	}
	return nil
}
