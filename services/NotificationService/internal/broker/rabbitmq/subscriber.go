package rabbitmq

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	outPkg "github.com/ReilEgor/Vaca/pkg"
	amqp "github.com/rabbitmq/amqp091-go"
)

const (
	// deadLetterSuffix names the queue where unreadable messages are parked (ТЗ 4.2).
	deadLetterSuffix = ".dlq"
	redeliveryDelay  = 5 * time.Second
	prefetch         = 1
)

// Handler processes one batch of scraped vacancies.
type Handler func(ctx context.Context, result outPkg.ScrapeResult) error

// Subscriber consumes the notification queue.
type Subscriber struct {
	ch     *amqp.Channel
	queue  string
	handle Handler
	delay  time.Duration
	logger *slog.Logger
}

// NewSubscriber builds a consumer of the queue.
func NewSubscriber(ch *amqp.Channel, queue string, handle Handler) *Subscriber {
	return &Subscriber{
		ch: ch, queue: queue, handle: handle, delay: redeliveryDelay,
		logger: slog.With(slog.String("component", "subscriber")),
	}
}

// Listen consumes until the context is canceled; a closed channel is an error so the process restarts.
func (s *Subscriber) Listen(ctx context.Context) error {
	for _, q := range []string{s.queue, s.queue + deadLetterSuffix} {
		if _, err := s.ch.QueueDeclare(q, true, false, false, false, nil); err != nil {
			return fmt.Errorf("declare queue %s: %w", q, err)
		}
	}
	if err := s.ch.Qos(prefetch, 0, false); err != nil {
		return fmt.Errorf("set prefetch: %w", err)
	}
	msgs, err := s.ch.ConsumeWithContext(ctx, s.queue, "", false, false, false, false, nil)
	if err != nil {
		return fmt.Errorf("consume: %w", err)
	}
	for {
		select {
		case <-ctx.Done():
			return nil
		case msg, ok := <-msgs:
			if !ok {
				if ctx.Err() != nil {
					return nil //nolint:nilerr // a canceled context is a normal shutdown.
				}
				return errors.New("the delivery channel was closed")
			}
			if err = s.process(ctx, msg); err != nil {
				return err
			}
		}
	}
}

// process acknowledges only after the work is stored, so a crash never loses a message.
func (s *Subscriber) process(ctx context.Context, msg amqp.Delivery) error {
	var result outPkg.ScrapeResult
	if err := json.Unmarshal(msg.Body, &result); err != nil {
		s.logger.Error("unreadable message moved to the dead letter queue", slog.Any("error", err))
		if err = s.ch.PublishWithContext(ctx, "", s.queue+deadLetterSuffix, false, false, amqp.Publishing{
			DeliveryMode: amqp.Persistent, ContentType: msg.ContentType, Body: msg.Body,
		}); err != nil {
			return fmt.Errorf("publish dead letter: %w", err)
		}
		return ack(msg)
	}
	if err := s.handle(ctx, result); err != nil {
		s.logger.Warn("message will be redelivered", slog.Any("error", err))
		select {
		case <-ctx.Done():
		case <-time.After(s.delay):
		}
		if err = msg.Nack(false, true); err != nil {
			return fmt.Errorf("nack: %w", err)
		}
		return nil
	}
	return ack(msg)
}

func ack(msg amqp.Delivery) error {
	if err := msg.Ack(false); err != nil {
		return fmt.Errorf("ack: %w", err)
	}
	return nil
}
