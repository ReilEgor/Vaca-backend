package usecase

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ReilEgor/Vaca/services/NotificationService/internal/domain"
)

type stubSender struct {
	chats []int64
	err   error
}

func (s *stubSender) Send(_ context.Context, chatID int64, _ string) error {
	s.chats = append(s.chats, chatID)
	return s.err
}

func staffNotifier(repo *fakeRepo, sender domain.Sender) *Notifier {
	settings := domain.Settings{Frequency: "instant", Types: []domain.Type{domain.TypeSystem}}
	people := fakeSource{list: []domain.Recipient{
		{UserID: "a1", ChatID: 1, Role: "admin", Settings: settings},
		{UserID: "m1", ChatID: 2, Role: "manager", Settings: settings},
	}}
	n := NewNotifier(repo, people, sender, Options{PerUserHourlyLimit: 10, MaxAttempts: 3})
	n.now = func() time.Time { return fixedNow }
	return n
}

func TestNotifyAdmins(t *testing.T) {
	repo := newRepo()

	require.NoError(t, staffNotifier(repo, &stubSender{}).
		NotifyAdmins(context.Background(), "monitor:x", "Service is down: x", "boom"))

	require.Len(t, repo.enqueued, 1, "only administrators are told")
	assert.Equal(t, "a1", repo.enqueued[0].UserID)
}

func TestSendTest(t *testing.T) {
	ctx := context.Background()
	sender := &stubSender{}

	require.NoError(t, staffNotifier(newRepo(), sender).SendTest(ctx, "m1", "hi"))
	assert.Equal(t, []int64{2}, sender.chats)

	require.ErrorIs(t, staffNotifier(newRepo(), sender).SendTest(ctx, "nobody", "hi"), domain.ErrInvalidInput)
	off := &stubSender{err: domain.ErrChannelDisabled}
	require.ErrorIs(t, staffNotifier(newRepo(), off).SendTest(ctx, "a1", "hi"), domain.ErrInvalidInput)
}

func TestDisabledChannelKeepsTheMessage(t *testing.T) {
	repo := newRepo()
	repo.claimed = []domain.Notification{{ID: 7, UserID: "a1", ChatID: 1, Type: domain.TypeSystem, Attempts: 3}}

	require.NoError(
		t,
		staffNotifier(repo, &stubSender{err: domain.ErrChannelDisabled}).DispatchOnce(context.Background()),
	)

	assert.Empty(t, repo.failed, "even the last attempt is not spent on a closed channel")
	assert.Equal(t, []int64{7}, repo.postponed[fixedNow.Add(disabledRecheck)])
}
