//go:build integration

package postgres

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"

	tcpostgres "github.com/testcontainers/testcontainers-go/modules/postgres"

	"github.com/ReilEgor/Vaca/services/NotificationService/internal/domain"
)

func newTestRepo(t *testing.T) *Repository {
	t.Helper()
	ctx := context.Background()
	container, err := tcpostgres.Run(ctx, "postgres:16-alpine",
		tcpostgres.WithDatabase("n"), tcpostgres.WithUsername("test"), tcpostgres.WithPassword("test"),
		testcontainers.WithWaitStrategy(wait.ForLog("database system is ready to accept connections").
			WithOccurrence(2).WithStartupTimeout(60*time.Second)))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, container.Terminate(context.WithoutCancel(ctx))) })
	dsn, err := container.ConnectionString(ctx, "sslmode=disable")
	require.NoError(t, err)
	repo, cleanup, err := Open(ctx, dsn)
	require.NoError(t, err)
	t.Cleanup(cleanup)
	return repo
}

func TestOutbox(t *testing.T) {
	repo := newTestRepo(t)
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Microsecond)
	item := func(key string, at time.Time) domain.Notification {
		return domain.Notification{
			UserID: "u1", ChatID: 5, RecipientName: "Ann", Type: domain.TypeNewVacancy,
			DedupKey: key, Title: key, NotBefore: at,
		}
	}

	added, err := repo.Enqueue(ctx, []domain.Notification{
		item("a", now), item("b", now), item("later", now.Add(time.Hour)), item("a", now),
	})
	require.NoError(t, err)
	assert.Equal(t, 3, added, "the repeated key is skipped")

	claimed, err := repo.Claim(ctx, now, time.Minute, 10)
	require.NoError(t, err)
	require.Len(t, claimed, 2, "only due rows")
	assert.Equal(t, "a", claimed[0].Title)
	assert.Equal(t, 1, claimed[0].Attempts)
	assert.EqualValues(t, 5, claimed[0].ChatID)

	again, err := repo.Claim(ctx, now, time.Minute, 10)
	require.NoError(t, err)
	assert.Empty(t, again, "leased rows are not claimed twice")

	require.NoError(t, repo.MarkSent(ctx, "u1", []int64{claimed[0].ID}, now))
	n, err := repo.DeliveriesSince(ctx, "u1", now.Add(-time.Hour))
	require.NoError(t, err)
	assert.Equal(t, 1, n)

	second := []int64{claimed[1].ID}
	require.NoError(t, repo.Retry(ctx, second, now, "timeout"))
	require.NoError(t, repo.Postpone(ctx, second, now))
	claimed, err = repo.Claim(ctx, now, time.Minute, 10)
	require.NoError(t, err)
	require.Len(t, claimed, 1)
	assert.Equal(t, 1, claimed[0].Attempts, "postponing gives the attempt back")
	assert.Equal(t, "timeout", claimed[0].LastError)

	require.NoError(t, repo.MarkFailed(ctx, second, "blocked"))
	stats, err := repo.Stats(ctx)
	require.NoError(t, err)
	assert.Equal(t, domain.Stats{Pending: 1, Sent: 1, Failed: 1}, stats)

	failed, total, err := repo.List(ctx, domain.LogFilter{Status: domain.StatusFailed, Limit: 10})
	require.NoError(t, err)
	assert.EqualValues(t, 1, total)
	assert.Equal(t, "blocked", failed[0].LastError)

	require.NoError(t, repo.Requeue(ctx, second[0], now))
	require.ErrorIs(t, repo.Requeue(ctx, second[0], now), domain.ErrNotFound, "only failed rows")

	mine, total, err := repo.List(ctx, domain.LogFilter{UserID: "u1", Limit: 2})
	require.NoError(t, err)
	assert.EqualValues(t, 3, total)
	assert.Len(t, mine, 2)

	_, err = repo.GetTemplate(ctx, "message")
	require.ErrorIs(t, err, domain.ErrNotFound)
	_, err = repo.SaveTemplate(ctx, "message", "one")
	require.NoError(t, err)
	_, err = repo.SaveTemplate(ctx, "message", "two")
	require.NoError(t, err)
	tmpl, err := repo.GetTemplate(ctx, "message")
	require.NoError(t, err)
	assert.Equal(t, "two", tmpl.Body)
}
