package usecase

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/ReilEgor/Vaca/services/NotificationService/internal/domain"
)

const roleAdmin = "admin"

// SendTest sends a message to the chat of one user right away, to check the channel.
func (n *Notifier) SendTest(ctx context.Context, userID, text string) error {
	recipients, err := n.recipients.Recipients(ctx)
	if err != nil {
		return fmt.Errorf("get recipients: %w", err)
	}
	for _, r := range recipients {
		if r.UserID != userID {
			continue
		}
		err := n.sender.Send(ctx, r.ChatID, text)
		if errors.Is(err, domain.ErrChannelDisabled) || errors.Is(err, domain.ErrPermanent) {
			return fmt.Errorf("%w: %w", domain.ErrInvalidInput, err)
		}
		if err != nil {
			return fmt.Errorf("send the test message: %w", err)
		}
		return nil
	}
	return fmt.Errorf("%w: connect Telegram in your profile first", domain.ErrInvalidInput)
}

// NotifyAdmins queues a system message for every administrator with a linked chat.
func (n *Notifier) NotifyAdmins(ctx context.Context, key, title, body string) error {
	recipients, err := n.recipients.Recipients(ctx)
	if err != nil {
		return fmt.Errorf("get recipients: %w", err)
	}
	var errs []error
	for _, r := range recipients {
		if r.Role != roleAdmin {
			continue
		}
		dedup := key + ":" + strconv.FormatInt(n.now().Truncate(time.Second).Unix(), 10)
		errs = append(errs, n.Notify(ctx, r.UserID, domain.TypeSystem, dedup, title, body))
	}
	return errors.Join(errs...)
}
