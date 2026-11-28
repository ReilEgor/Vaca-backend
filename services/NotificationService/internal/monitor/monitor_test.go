package monitor

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMonitor(t *testing.T) {
	var status atomic.Int32
	status.Store(http.StatusOK)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(int(status.Load()))
	}))
	t.Cleanup(server.Close)

	targets := ParseTargets(" api=" + server.URL + ", broken, =x")
	require.Equal(t, []Target{{Name: "api", URL: server.URL}}, targets)
	var alarms []bool
	m := New(targets, func(_ context.Context, s Status) { alarms = append(alarms, s.Healthy) })
	ctx := context.Background()

	m.CheckOnce(ctx)
	status.Store(http.StatusInternalServerError)
	m.CheckOnce(ctx)
	assert.Empty(t, alarms, "one failure is not an alarm")
	assert.True(t, m.Statuses()[0].Healthy)

	m.CheckOnce(ctx)
	m.CheckOnce(ctx)
	assert.Equal(t, []bool{false}, alarms, "a failure is reported once")
	assert.Contains(t, m.Statuses()[0].Error, "500")

	status.Store(http.StatusOK)
	m.CheckOnce(ctx)
	assert.Equal(t, []bool{false, true}, alarms)

	m.Run(ctx, 0) // a zero interval returns at once
	New(nil, nil).Run(ctx, time.Second)
}
