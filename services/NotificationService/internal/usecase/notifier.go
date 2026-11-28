// Package usecase implements matching, queueing and delivery of notifications.
package usecase

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"text/template"
	"time"

	outPkg "github.com/ReilEgor/Vaca/pkg"

	"github.com/ReilEgor/Vaca/services/NotificationService/internal/domain"
)

// Template names that the admin can edit.
const (
	TemplateVacancies = "vacancy_digest"
	TemplateMessage   = "message"
)

const (
	maxPageSize  = 100
	defaultPage  = 20
	maxTextRunes = 4000
)

// defaultTemplates are used until an admin saves their own.
var defaultTemplates = map[string]string{
	TemplateVacancies: "{{.Name}}, new vacancies for you:\n{{range .Items}}\n• {{.Title}}\n{{.Body}}\n{{.Link}}\n{{end}}",
	TemplateMessage:   "{{.Name}}, {{range .Items}}{{.Title}}\n{{.Body}}{{end}}",
}

type templateData struct {
	Name  string
	Items []domain.Notification
}

// Options tune delivery.
type Options struct {
	// PerUserHourlyLimit caps the messages one user receives within an hour.
	PerUserHourlyLimit int
	MaxAttempts        int
	RetryBase          time.Duration
	Lease              time.Duration
	BatchSize          int
	// DigestSize caps the notifications merged into one message.
	DigestSize int
	// Limits, when set, replaces the hourly limit and the attempts with the administrator's ones.
	Limits func(ctx context.Context, perHour, attempts int) (int, int)
}

// Notifier implements domain.Notifier and the delivery loop.
type Notifier struct {
	repo       domain.Repository
	recipients domain.RecipientSource
	sender     domain.Sender
	opts       Options
	now        func() time.Time
	logger     *slog.Logger
}

// NewNotifier builds the use case.
func NewNotifier(
	repo domain.Repository, recipients domain.RecipientSource, sender domain.Sender, opts Options,
) *Notifier {
	return &Notifier{
		repo:       repo,
		recipients: recipients,
		sender:     sender,
		opts:       opts,
		now:        time.Now,
		logger:     slog.With(slog.String("component", "notifier")),
	}
}

// HandleVacancies queues one notification per (recipient, matching vacancy); repeats are ignored by the outbox.
func (n *Notifier) HandleVacancies(ctx context.Context, result outPkg.ScrapeResult) error {
	if len(result.Vacancies) == 0 {
		return nil
	}
	recipients, err := n.recipients.Recipients(ctx)
	if err != nil {
		return fmt.Errorf("get recipients: %w", err)
	}
	now := n.now()
	var items []domain.Notification
	for _, r := range recipients {
		at, ok := deliveryTime(r.Settings, domain.TypeNewVacancy, now)
		if !ok {
			continue
		}
		for _, v := range result.Vacancies {
			if !matchesAny(r.Subscriptions, v) {
				continue
			}
			items = append(items, domain.Notification{
				UserID:        r.UserID,
				ChatID:        r.ChatID,
				RecipientName: r.DisplayName,
				Type:          domain.TypeNewVacancy,
				DedupKey:      dedupKey(v),
				Title:         v.Title,
				Body:          vacancySummary(v),
				Link:          v.Link,
				NotBefore:     at,
			})
		}
	}
	if len(items) == 0 {
		return nil
	}
	added, err := n.repo.Enqueue(ctx, items)
	if err != nil {
		return fmt.Errorf("enqueue: %w", err)
	}
	n.logger.Info("vacancy notifications queued", slog.Int("added", added), slog.Int("matched", len(items)))
	return nil
}

func matchesAny(filters []domain.Filter, v outPkg.Vacancy) bool {
	for _, f := range filters {
		if Matches(f, v) {
			return true
		}
	}
	return false
}

// dedupKey identifies a vacancy across scrapes: the link, or title and company when there is none.
func dedupKey(v outPkg.Vacancy) string {
	key := v.Link
	if key == "" {
		key = strings.ToLower(v.Title + "|" + v.Company)
	}
	return "vacancy:" + key
}

func vacancySummary(v outPkg.Vacancy) string {
	parts := make([]string, 0, 3)
	for _, p := range []string{v.Company, v.Location, v.Salary} {
		if p = strings.TrimSpace(p); p != "" {
			parts = append(parts, p)
		}
	}
	return strings.Join(parts, " · ")
}

// Notify queues a direct message for one user.
func (n *Notifier) Notify(ctx context.Context, userID string, t domain.Type, key, title, body string) error {
	if userID == "" || key == "" || title == "" || !t.Valid() {
		return fmt.Errorf("%w: user_id, a known type, dedup_key and title are required", domain.ErrInvalidInput)
	}
	recipients, err := n.recipients.Recipients(ctx)
	if err != nil {
		return fmt.Errorf("get recipients: %w", err)
	}
	for _, r := range recipients {
		if r.UserID != userID {
			continue
		}
		at, ok := deliveryTime(r.Settings, t, n.now())
		if !ok {
			return nil // the user opted out
		}
		if _, err = n.repo.Enqueue(ctx, []domain.Notification{{
			UserID: r.UserID, ChatID: r.ChatID, RecipientName: r.DisplayName, Type: t,
			DedupKey: key, Title: title, Body: body, NotBefore: at,
		}}); err != nil {
			return fmt.Errorf("enqueue: %w", err)
		}
		return nil
	}
	return fmt.Errorf("%w: the user has no linked chat", domain.ErrNotFound)
}

// Broadcast queues a system message for a segment of users.
func (n *Notifier) Broadcast(ctx context.Context, plan, title, body string) (int, error) {
	title, body = strings.TrimSpace(title), strings.TrimSpace(body)
	if title == "" || body == "" || len([]rune(title+body)) > maxTextRunes {
		return 0, fmt.Errorf("%w: title and body are required and limited to %d characters",
			domain.ErrInvalidInput, maxTextRunes)
	}
	if plan != "" && plan != "default" && plan != "pro" {
		return 0, fmt.Errorf("%w: unknown plan %q", domain.ErrInvalidInput, plan)
	}
	recipients, err := n.recipients.Recipients(ctx)
	if err != nil {
		return 0, fmt.Errorf("get recipients: %w", err)
	}
	now := n.now()
	sum := sha256.Sum256([]byte(title + "\x00" + body))
	// The key repeats within a day, so a double click does not send the same broadcast twice.
	key := "broadcast:" + now.UTC().Format(time.DateOnly) + ":" + hex.EncodeToString(sum[:8])

	var items []domain.Notification
	for _, r := range recipients {
		if plan != "" && r.Plan != plan {
			continue
		}
		at, ok := deliveryTime(r.Settings, domain.TypeSystem, now)
		if !ok {
			continue
		}
		items = append(items, domain.Notification{
			UserID: r.UserID, ChatID: r.ChatID, RecipientName: r.DisplayName, Type: domain.TypeSystem,
			DedupKey: key, Title: title, Body: body, NotBefore: at,
		})
	}
	if len(items) == 0 {
		return 0, nil
	}
	added, err := n.repo.Enqueue(ctx, items)
	if err != nil {
		return 0, fmt.Errorf("enqueue: %w", err)
	}
	return added, nil
}

// History returns the notifications of one user, newest first.
func (n *Notifier) History(
	ctx context.Context, userID string, limit, offset int,
) ([]domain.Notification, int64, error) {
	if userID == "" {
		return nil, 0, fmt.Errorf("%w: no user", domain.ErrInvalidInput)
	}
	return n.Log(ctx, domain.LogFilter{UserID: userID, Limit: limit, Offset: offset})
}

// Log returns the delivery journal.
func (n *Notifier) Log(ctx context.Context, f domain.LogFilter) ([]domain.Notification, int64, error) {
	if f.Limit <= 0 {
		f.Limit = defaultPage
	}
	f.Limit = min(f.Limit, maxPageSize)
	f.Offset = max(f.Offset, 0)
	items, total, err := n.repo.List(ctx, f)
	if err != nil {
		return nil, 0, fmt.Errorf("list: %w", err)
	}
	return items, total, nil
}

// Stats returns the delivery statistics.
func (n *Notifier) Stats(ctx context.Context) (domain.Stats, error) {
	s, err := n.repo.Stats(ctx)
	if err != nil {
		return domain.Stats{}, fmt.Errorf("stats: %w", err)
	}
	return s, nil
}

// Resend puts a failed notification back into the queue.
func (n *Notifier) Resend(ctx context.Context, id int64) error {
	if err := n.repo.Requeue(ctx, id, n.now()); err != nil {
		return fmt.Errorf("requeue: %w", err)
	}
	return nil
}

// GetTemplate returns the saved template or the default one.
func (n *Notifier) GetTemplate(ctx context.Context, name string) (*domain.Template, error) {
	def, known := defaultTemplates[name]
	if !known {
		return nil, domain.ErrNotFound
	}
	t, err := n.repo.GetTemplate(ctx, name)
	if errors.Is(err, domain.ErrNotFound) {
		return &domain.Template{Name: name, Body: def}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get template: %w", err)
	}
	return t, nil
}

// SaveTemplate stores a template after checking that it renders.
func (n *Notifier) SaveTemplate(ctx context.Context, name, body string) (*domain.Template, error) {
	if _, known := defaultTemplates[name]; !known {
		return nil, domain.ErrNotFound
	}
	sample := templateData{Name: "Ann", Items: []domain.Notification{{Title: "t", Body: "b", Link: "l"}}}
	text, err := render(body, sample)
	if err != nil || strings.TrimSpace(text) == "" {
		return nil, fmt.Errorf("%w: the template does not render to a message", domain.ErrInvalidInput)
	}
	t, err := n.repo.SaveTemplate(ctx, name, body)
	if err != nil {
		return nil, fmt.Errorf("save template: %w", err)
	}
	return t, nil
}

func render(body string, data templateData) (string, error) {
	tmpl, err := template.New("message").Parse(body)
	if err != nil {
		return "", fmt.Errorf("parse template: %w", err)
	}
	var buf bytes.Buffer
	if err = tmpl.Execute(&buf, data); err != nil {
		return "", fmt.Errorf("execute template: %w", err)
	}
	return buf.String(), nil
}
