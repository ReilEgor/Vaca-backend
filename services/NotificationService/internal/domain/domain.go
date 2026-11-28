// Package domain holds the entities, errors and ports of the NotificationService.
package domain

import (
	"context"
	"errors"
	"time"

	outPkg "github.com/ReilEgor/Vaca/pkg"
)

// Errors of the service.
var (
	ErrNotFound     = errors.New("not found")
	ErrInvalidInput = errors.New("invalid input")
	// ErrPermanent marks a delivery that will never succeed, e.g. the user blocked the bot.
	ErrPermanent = errors.New("permanent delivery failure")
	// ErrChannelDisabled means the administrator has turned the channel off; the message waits.
	ErrChannelDisabled = errors.New("the delivery channel is turned off")
)

// Type is the kind of a notification; the user can opt out of every kind except a broadcast of type system.
type Type string

// Notification types, matching the settings of the UserService.
const (
	TypeNewVacancy Type = "new_vacancy"
	TypeBilling    Type = "billing"
	TypeSystem     Type = "system"
)

// Valid reports whether the type is known.
func (t Type) Valid() bool { return t == TypeNewVacancy || t == TypeBilling || t == TypeSystem }

// Status is the delivery state of a notification.
type Status string

// Delivery states.
const (
	StatusPending Status = "pending"
	StatusSent    Status = "sent"
	StatusFailed  Status = "failed"
)

// Notification is one item of the outbox; it is delivered at least once and never duplicated per DedupKey.
type Notification struct {
	ID        int64      `json:"id"`
	UserID    string     `json:"user_id"`
	ChatID    int64      `json:"-"`
	Type      Type       `json:"type"`
	DedupKey  string     `json:"-"`
	Title     string     `json:"title"`
	Body      string     `json:"body"`
	Link      string     `json:"link,omitempty"`
	Status    Status     `json:"status"`
	Attempts  int        `json:"attempts"`
	LastError string     `json:"last_error,omitempty"`
	NotBefore time.Time  `json:"not_before"`
	CreatedAt time.Time  `json:"created_at"`
	SentAt    *time.Time `json:"sent_at,omitempty"`
	// RecipientName personalizes the message.
	RecipientName string `json:"-"`
}

// Filter is a saved search of a user.
type Filter struct {
	Keyword   string `json:"keyword"`
	Location  string `json:"location"`
	MinSalary int    `json:"min_salary"`
}

// Settings are the delivery preferences of a user.
type Settings struct {
	Frequency  string     `json:"frequency"`
	Types      []Type     `json:"types"`
	Muted      bool       `json:"muted"`
	MutedUntil *time.Time `json:"muted_until"`
}

// Recipient is a user with a linked Telegram chat, as reported by the UserService.
type Recipient struct {
	UserID        string   `json:"user_id"`
	DisplayName   string   `json:"display_name"`
	ChatID        int64    `json:"chat_id"`
	Plan          string   `json:"plan"`
	Role          string   `json:"role"`
	Settings      Settings `json:"settings"`
	Subscriptions []Filter `json:"subscriptions"`
}

// Template is an editable message template.
type Template struct {
	Name      string    `json:"name"`
	Body      string    `json:"body"`
	UpdatedAt time.Time `json:"updated_at"`
}

// Stats is the delivery statistics of the outbox.
type Stats struct {
	Pending int64 `json:"pending"`
	Sent    int64 `json:"sent"`
	Failed  int64 `json:"failed"`
}

// LogFilter narrows the outbox listing; empty fields match everything.
type LogFilter struct {
	UserID string
	Status Status
	Limit  int
	Offset int
}

// Repository is the outbox and template storage.
type Repository interface {
	// Enqueue inserts the notifications, skipping those whose (user, dedup key) already exists,
	// and returns the number inserted.
	Enqueue(ctx context.Context, items []Notification) (int, error)
	// Claim leases up to limit due pending notifications until now+lease and counts one attempt for each.
	Claim(ctx context.Context, now time.Time, lease time.Duration, limit int) ([]Notification, error)
	MarkSent(ctx context.Context, userID string, ids []int64, now time.Time) error
	// Postpone moves the notifications to a later time without counting the last claim as an attempt.
	Postpone(ctx context.Context, ids []int64, until time.Time) error
	// Retry records a temporary failure and schedules the next attempt.
	Retry(ctx context.Context, ids []int64, until time.Time, reason string) error
	MarkFailed(ctx context.Context, ids []int64, reason string) error
	// DeliveriesSince counts the messages sent to the user after the given moment.
	DeliveriesSince(ctx context.Context, userID string, since time.Time) (int, error)

	List(ctx context.Context, f LogFilter) ([]Notification, int64, error)
	Stats(ctx context.Context) (Stats, error)
	// Requeue puts a failed notification back into the queue.
	Requeue(ctx context.Context, id int64, now time.Time) error

	GetTemplate(ctx context.Context, name string) (*Template, error)
	SaveTemplate(ctx context.Context, name, body string) (*Template, error)
}

// RecipientSource provides the users that can receive messages.
type RecipientSource interface {
	Recipients(ctx context.Context) ([]Recipient, error)
}

// Sender delivers a text to a chat; it wraps ErrPermanent when a retry is useless.
type Sender interface {
	Send(ctx context.Context, chatID int64, text string) error
}

// Notifier is the application logic seen by the transports.
type Notifier interface {
	// HandleVacancies matches scraped vacancies against the filters of every recipient.
	HandleVacancies(ctx context.Context, result outPkg.ScrapeResult) error
	// Notify enqueues a direct message, e.g. a billing reminder.
	Notify(ctx context.Context, userID string, t Type, dedupKey, title, body string) error
	// Broadcast enqueues a message for every recipient of the segment; an empty plan means everyone.
	Broadcast(ctx context.Context, plan, title, body string) (int, error)

	History(ctx context.Context, userID string, limit, offset int) ([]Notification, int64, error)
	Log(ctx context.Context, f LogFilter) ([]Notification, int64, error)
	Stats(ctx context.Context) (Stats, error)
	Resend(ctx context.Context, id int64) error
	GetTemplate(ctx context.Context, name string) (*Template, error)
	SaveTemplate(ctx context.Context, name, body string) (*Template, error)
	// SendTest sends a message to the chat of one user right away.
	SendTest(ctx context.Context, userID, text string) error
}
