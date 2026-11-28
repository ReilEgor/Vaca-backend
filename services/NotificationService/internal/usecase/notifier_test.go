package usecase

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	outPkg "github.com/ReilEgor/Vaca/pkg"

	"github.com/ReilEgor/Vaca/services/NotificationService/internal/domain"
)

var fixedNow = time.Date(2026, 5, 1, 12, 30, 0, 0, time.UTC)

// fakeRepo records what the use case asked for.
type fakeRepo struct {
	domain.Repository

	enqueued  []domain.Notification
	claimed   []domain.Notification
	sent      []int64
	failed    []int64
	retried   []int64
	retryAt   time.Time
	postponed map[time.Time][]int64
	delivered int
	templates map[string]string
}

func newRepo() *fakeRepo {
	return &fakeRepo{postponed: map[time.Time][]int64{}, templates: map[string]string{}}
}

func (r *fakeRepo) Enqueue(_ context.Context, items []domain.Notification) (int, error) {
	r.enqueued = append(r.enqueued, items...)
	return len(items), nil
}

func (r *fakeRepo) Claim(context.Context, time.Time, time.Duration, int) ([]domain.Notification, error) {
	return r.claimed, nil
}

func (r *fakeRepo) MarkSent(_ context.Context, _ string, ids []int64, _ time.Time) error {
	r.sent = append(r.sent, ids...)
	return nil
}

func (r *fakeRepo) Postpone(_ context.Context, ids []int64, until time.Time) error {
	r.postponed[until] = append(r.postponed[until], ids...)
	return nil
}

func (r *fakeRepo) Retry(_ context.Context, ids []int64, until time.Time, _ string) error {
	r.retried, r.retryAt = ids, until
	return nil
}

func (r *fakeRepo) MarkFailed(_ context.Context, ids []int64, _ string) error {
	r.failed = ids
	return nil
}

func (r *fakeRepo) DeliveriesSince(context.Context, string, time.Time) (int, error) {
	return r.delivered, nil
}

func (r *fakeRepo) GetTemplate(_ context.Context, name string) (*domain.Template, error) {
	if body, ok := r.templates[name]; ok {
		return &domain.Template{Name: name, Body: body}, nil
	}
	return nil, domain.ErrNotFound
}

func (r *fakeRepo) SaveTemplate(_ context.Context, name, body string) (*domain.Template, error) {
	r.templates[name] = body
	return &domain.Template{Name: name, Body: body}, nil
}

type fakeSource struct {
	list []domain.Recipient
	err  error
}

func (s fakeSource) Recipients(context.Context) ([]domain.Recipient, error) { return s.list, s.err }

type fakeSender struct {
	err   error
	texts []string
}

func (s *fakeSender) Send(_ context.Context, _ int64, text string) error {
	s.texts = append(s.texts, text)
	return s.err
}

func newNotifier(repo *fakeRepo, src fakeSource, sender *fakeSender) *Notifier {
	n := NewNotifier(repo, src, sender, Options{
		PerUserHourlyLimit: 3, MaxAttempts: 3, RetryBase: time.Minute, Lease: time.Minute,
		BatchSize: 100, DigestSize: 2,
	})
	n.now = func() time.Time { return fixedNow }
	return n
}

var allTypes = []domain.Type{domain.TypeNewVacancy, domain.TypeBilling, domain.TypeSystem}

func recipient(id string, filters ...domain.Filter) domain.Recipient {
	return domain.Recipient{
		UserID: id, DisplayName: "Ann", ChatID: 7, Plan: "default",
		Settings:      domain.Settings{Frequency: "instant", Types: allTypes},
		Subscriptions: filters,
	}
}

func TestMatches(t *testing.T) {
	v := outPkg.Vacancy{
		Title: "Senior Go Developer", Location: "Kyiv, remote", Salary: "$3 000–4 500",
		Requirements: "PostgreSQL, C++ is a plus",
	}
	tests := []struct {
		name   string
		filter domain.Filter
		want   bool
	}{
		{"word in title", domain.Filter{Keyword: "go"}, true},
		{"all words required", domain.Filter{Keyword: "go postgresql"}, true},
		{"one word missing", domain.Filter{Keyword: "go rust"}, false},
		{"part of a word does not match", domain.Filter{Keyword: "develop"}, false},
		{"symbols are fine", domain.Filter{Keyword: "c++"}, true},
		{"empty keyword matches nothing", domain.Filter{Keyword: " "}, false},
		{"location substring", domain.Filter{Keyword: "go", Location: "kyiv"}, true},
		{"other location", domain.Filter{Keyword: "go", Location: "Lviv"}, false},
		{"salary reached by the upper bound", domain.Filter{Keyword: "go", MinSalary: 4500}, true},
		{"salary too low", domain.Filter{Keyword: "go", MinSalary: 4501}, false},
	}
	for _, tt := range tests {
		assert.Equal(t, tt.want, Matches(tt.filter, v), tt.name)
	}
	assert.False(t, Matches(domain.Filter{Keyword: "go", MinSalary: 1}, outPkg.Vacancy{Title: "Go"}),
		"unknown salary does not satisfy a minimum")
	assert.False(t, Matches(domain.Filter{Keyword: "go"}, outPkg.Vacancy{Title: "Google ads"}))
}

func TestMaxSalary(t *testing.T) {
	for in, want := range map[string]int{
		"":                  0,
		"negotiable":        0,
		"$5000":             5000,
		"3,000 - 4,500 USD": 4500,
		"від 40 000 грн":    40000,
		"2000 3000":         3000,
		"1 25":              25,
		"100 2000":          2000,
	} {
		assert.Equal(t, want, MaxSalary(in), in)
	}
}

func TestDeliveryTime(t *testing.T) {
	later := fixedNow.Add(48 * time.Hour)
	tests := []struct {
		name   string
		s      domain.Settings
		want   time.Time
		wantOK bool
	}{
		{"instant", domain.Settings{Frequency: "instant", Types: allTypes}, fixedNow, true},
		{
			"hourly",
			domain.Settings{Frequency: "hourly", Types: allTypes},
			time.Date(2026, 5, 1, 13, 0, 0, 0, time.UTC), true,
		},
		{
			"daily after nine goes to tomorrow",
			domain.Settings{Frequency: "daily", Types: allTypes},
			time.Date(2026, 5, 2, 9, 0, 0, 0, time.UTC), true,
		},
		{"opted out of the type", domain.Settings{Frequency: "instant"}, time.Time{}, false},
		{"muted forever", domain.Settings{Types: allTypes, Muted: true}, time.Time{}, false},
		{"muted until later", domain.Settings{Types: allTypes, Muted: true, MutedUntil: &later}, later, true},
	}
	for _, tt := range tests {
		got, ok := deliveryTime(tt.s, domain.TypeNewVacancy, fixedNow)
		assert.Equal(t, tt.wantOK, ok, tt.name)
		assert.True(t, tt.want.Equal(got), "%s: %s", tt.name, got)
	}
}

func TestHandleVacancies(t *testing.T) {
	ctx := context.Background()
	result := outPkg.ScrapeResult{Vacancies: []outPkg.Vacancy{
		{Title: "Go dev", Link: "https://x/1", Company: "Acme"},
		{Title: "Java dev", Link: "https://x/2"},
		{Title: "Go lead"},
	}}

	t.Run("only matching vacancies of subscribed users are queued", func(t *testing.T) {
		repo := newRepo()
		optedOut := recipient("u2", domain.Filter{Keyword: "go"})
		optedOut.Settings.Types = nil
		n := newNotifier(repo, fakeSource{list: []domain.Recipient{
			recipient("u1", domain.Filter{Keyword: "go"}, domain.Filter{Keyword: "dev"}),
			optedOut,
			recipient("u3"),
		}}, &fakeSender{})

		require.NoError(t, n.HandleVacancies(ctx, result))

		require.Len(t, repo.enqueued, 3, "a vacancy matched by two filters is queued once")
		assert.Equal(t, "vacancy:https://x/1", repo.enqueued[0].DedupKey)
		assert.Equal(t, "Acme", repo.enqueued[0].Body)
		assert.Equal(t, "vacancy:go lead|", repo.enqueued[2].DedupKey)
	})

	t.Run("an unavailable user service is an error so the message is redelivered", func(t *testing.T) {
		n := newNotifier(newRepo(), fakeSource{err: errors.New("down")}, &fakeSender{})

		require.Error(t, n.HandleVacancies(ctx, result))
	})

	t.Run("an empty result asks nobody", func(t *testing.T) {
		n := newNotifier(newRepo(), fakeSource{err: errors.New("must not be called")}, &fakeSender{})

		require.NoError(t, n.HandleVacancies(ctx, outPkg.ScrapeResult{}))
	})
}

func TestNotifyAndBroadcast(t *testing.T) {
	ctx := context.Background()
	pro := recipient("pro")
	pro.Plan = "pro"
	src := fakeSource{list: []domain.Recipient{recipient("u1"), pro}}

	t.Run("direct message", func(t *testing.T) {
		repo := newRepo()
		n := newNotifier(repo, src, &fakeSender{})

		require.NoError(t, n.Notify(ctx, "u1", domain.TypeBilling, "k", "Renewal", "in 3 days"))
		require.Len(t, repo.enqueued, 1)
		require.ErrorIs(t, n.Notify(ctx, "ghost", domain.TypeBilling, "k", "t", ""), domain.ErrNotFound)
		require.ErrorIs(t, n.Notify(ctx, "u1", "spam", "k", "t", ""), domain.ErrInvalidInput)
	})

	t.Run("broadcast respects the segment and is idempotent within a day", func(t *testing.T) {
		repo := newRepo()
		n := newNotifier(repo, src, &fakeSender{})

		count, err := n.Broadcast(ctx, "pro", "News", "Hello")
		require.NoError(t, err)
		assert.Equal(t, 1, count)

		_, err = n.Broadcast(ctx, "", "News", "Hello")
		require.NoError(t, err)
		require.Len(t, repo.enqueued, 3)
		assert.Equal(t, repo.enqueued[0].DedupKey, repo.enqueued[1].DedupKey)
	})

	t.Run("broadcast validation", func(t *testing.T) {
		n := newNotifier(newRepo(), src, &fakeSender{})

		_, err := n.Broadcast(ctx, "", " ", "b")
		require.ErrorIs(t, err, domain.ErrInvalidInput)
		_, err = n.Broadcast(ctx, "gold", "t", "b")
		require.ErrorIs(t, err, domain.ErrInvalidInput)
	})
}

func claimed(count, attempts int) []domain.Notification {
	out := make([]domain.Notification, count)
	for i := range out {
		out[i] = domain.Notification{
			ID: int64(i + 1), UserID: "u1", ChatID: 7, RecipientName: "Ann", Type: domain.TypeNewVacancy,
			Title: fmt.Sprintf("job %d", i+1), Attempts: attempts,
		}
	}
	return out
}

func TestDispatch(t *testing.T) {
	ctx := context.Background()

	t.Run("sends a personalized digest and postpones the overflow", func(t *testing.T) {
		repo, sender := newRepo(), &fakeSender{}
		repo.claimed = claimed(3, 1)
		n := newNotifier(repo, fakeSource{}, sender)

		require.NoError(t, n.DispatchOnce(ctx))

		require.Len(t, sender.texts, 1)
		assert.Contains(t, sender.texts[0], "Ann")
		assert.Contains(t, sender.texts[0], "job 2")
		assert.NotContains(t, sender.texts[0], "job 3")
		assert.Equal(t, []int64{1, 2}, repo.sent)
		assert.Equal(t, []int64{3}, repo.postponed[fixedNow])
	})

	t.Run("the hourly limit postpones", func(t *testing.T) {
		repo, sender := newRepo(), &fakeSender{}
		repo.claimed, repo.delivered = claimed(1, 1), 3
		n := newNotifier(repo, fakeSource{}, sender)

		require.NoError(t, n.DispatchOnce(ctx))

		assert.Empty(t, sender.texts)
		assert.Equal(t, []int64{1}, repo.postponed[fixedNow.Add(time.Hour)])
	})

	t.Run("a temporary error is retried with backoff", func(t *testing.T) {
		repo := newRepo()
		repo.claimed = claimed(1, 2)
		n := newNotifier(repo, fakeSource{}, &fakeSender{err: errors.New("timeout")})

		require.NoError(t, n.DispatchOnce(ctx))

		assert.Equal(t, []int64{1}, repo.retried)
		assert.Equal(t, fixedNow.Add(2*time.Minute), repo.retryAt)
		assert.Empty(t, repo.failed)
	})

	for name, tc := range map[string]struct {
		attempts int
		err      error
	}{
		"a permanent error fails at once":   {1, domain.ErrPermanent},
		"the last attempt gives up as well": {3, errors.New("timeout")},
	} {
		t.Run(name, func(t *testing.T) {
			repo := newRepo()
			repo.claimed = claimed(1, tc.attempts)
			n := newNotifier(repo, fakeSource{}, &fakeSender{err: tc.err})

			require.NoError(t, n.DispatchOnce(ctx))

			assert.Equal(t, []int64{1}, repo.failed)
			assert.Empty(t, repo.retried)
		})
	}
}

func TestBackoffIsCapped(t *testing.T) {
	assert.Equal(t, time.Minute, backoff(time.Minute, 1))
	assert.Equal(t, 4*time.Minute, backoff(time.Minute, 3))
	assert.Equal(t, maxBackoff, backoff(time.Minute, 60))
}

func TestTemplates(t *testing.T) {
	ctx := context.Background()
	n := newNotifier(newRepo(), fakeSource{}, &fakeSender{})

	def, err := n.GetTemplate(ctx, TemplateVacancies)
	require.NoError(t, err)
	assert.Equal(t, defaultTemplates[TemplateVacancies], def.Body)

	_, err = n.SaveTemplate(ctx, TemplateMessage, "{{.Nope}}")
	require.ErrorIs(t, err, domain.ErrInvalidInput)
	_, err = n.SaveTemplate(ctx, TemplateMessage, "{{")
	require.ErrorIs(t, err, domain.ErrInvalidInput)
	_, err = n.SaveTemplate(ctx, "unknown", "x")
	require.ErrorIs(t, err, domain.ErrNotFound)

	_, err = n.SaveTemplate(ctx, TemplateMessage, "Hi {{.Name}}")
	require.NoError(t, err)
	got, err := n.GetTemplate(ctx, TemplateMessage)
	require.NoError(t, err)
	assert.Equal(t, "Hi {{.Name}}", got.Body)
}
