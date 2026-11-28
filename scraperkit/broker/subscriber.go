package broker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"

	outPkg "github.com/ReilEgor/Vaca/pkg"
	amqp "github.com/rabbitmq/amqp091-go"
)

var errChannelClosed = errors.New("rabbitmq channel closed")

// Executor runs one task.
type Executor interface {
	Execute(ctx context.Context, task outPkg.ScrapeTask) error
}

// Binding is the queue of one source on the task exchange.
type Binding struct {
	Queue      string
	RoutingKey string
	Exchange   string
}

// Listen hands the tasks of the queue to the executor until the context is canceled.
func Listen(ctx context.Context, ch *amqp.Channel, binding Binding, executor Executor) error {
	if err := ch.ExchangeDeclare(binding.Exchange, "direct", true, false, false, false, nil); err != nil {
		return fmt.Errorf("declare exchange: %w", err)
	}
	if _, err := ch.QueueDeclare(binding.Queue, true, false, false, false, nil); err != nil {
		return fmt.Errorf("declare queue: %w", err)
	}
	if err := ch.QueueBind(binding.Queue, binding.RoutingKey, binding.Exchange, false, nil); err != nil {
		return fmt.Errorf("bind queue: %w", err)
	}
	messages, err := ch.Consume(binding.Queue, "", false, false, false, false, nil)
	if err != nil {
		return fmt.Errorf("consume: %w", err)
	}
	slog.Info("started listening for tasks", slog.String("queue", binding.Queue))
	for {
		select {
		case <-ctx.Done():
			return nil
		case delivery, ok := <-messages:
			if !ok {
				return errChannelClosed
			}
			handle(ctx, delivery, executor)
		}
	}
}

// handle drops a message that cannot be read and returns a failed task to the queue.
func handle(ctx context.Context, delivery amqp.Delivery, executor Executor) {
	var task outPkg.ScrapeTask
	err := json.Unmarshal(delivery.Body, &task)
	if err != nil {
		slog.Error("failed to unmarshal task", slog.Any("error", err))
		err = delivery.Nack(false, false)
	} else if execErr := executor.Execute(ctx, task); execErr != nil {
		slog.Error("failed to execute scrape task", slog.Any("task_id", task.ID), slog.Any("error", execErr))
		err = delivery.Nack(false, true)
	} else {
		err = delivery.Ack(false)
	}
	if err != nil {
		slog.Error("failed to answer the broker", slog.Any("error", err))
	}
}
