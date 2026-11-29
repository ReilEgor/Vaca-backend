// Package bot answers the messages people send to the Telegram bot, however they arrive.
package bot

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"github.com/ReilEgor/Vaca/services/NotificationService/internal/domain"
)

// Linker binds a chat to the account that issued the code.
type Linker interface {
	LinkTelegram(ctx context.Context, code string, chatID int64) error
}

// Update is the part of a Telegram update the bot reads.
type Update struct {
	ID      int64 `json:"update_id"`
	Message struct {
		Text string `json:"text"`
		Chat struct {
			ID   int64  `json:"id"`
			Type string `json:"type"`
		} `json:"chat"`
	} `json:"message"`
}

// Handle processes "/start CODE" or a bare code from a private chat. A bad code is answered, not an error;
// an error means the update should be delivered again.
func Handle(ctx context.Context, linker Linker, sender domain.Sender, u Update) error {
	chat := u.Message.Chat
	if chat.ID == 0 || chat.Type != "private" {
		return nil
	}
	code := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(u.Message.Text), "/start"))
	reply := "Send the code shown in your Vaca profile to link this chat."
	if code != "" {
		switch err := linker.LinkTelegram(ctx, code, chat.ID); {
		case err == nil:
			reply = "Done! This chat will receive your Vaca notifications."
		case errors.Is(err, domain.ErrInvalidInput):
			reply = "The code is invalid or expired. Generate a new one in your profile."
		default:
			return fmt.Errorf("link chat: %w", err)
		}
	}
	if err := sender.Send(ctx, chat.ID, reply); err != nil {
		slog.Warn("bot reply failed", slog.Any("error", err))
	}
	return nil
}
