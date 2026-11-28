// Package monitor watches the main services and tells the administrators about failures (ТЗ 4.2).
package monitor

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"
)

const (
	checkTimeout = 5 * time.Second
	// failuresToAlarm ignores a single lost request.
	failuresToAlarm = 2
)

// Target is one service and the address that answers 200 while it works.
type Target struct {
	Name string
	URL  string
}

// ParseTargets reads "name=url,name=url"; broken entries are skipped.
func ParseTargets(raw string) []Target {
	var out []Target
	for _, entry := range strings.Split(raw, ",") {
		name, url, ok := strings.Cut(strings.TrimSpace(entry), "=")
		if ok && name != "" && url != "" {
			out = append(out, Target{Name: name, URL: url})
		}
	}
	return out
}

// Status is the last known state of a service.
type Status struct {
	Name      string    `json:"name"`
	Healthy   bool      `json:"healthy"`
	Error     string    `json:"error,omitempty"`
	CheckedAt time.Time `json:"checked_at"`
	// Since is when the service entered the current state.
	Since time.Time `json:"since"`
}

// Alarm is called once when a service goes down and once when it comes back.
type Alarm func(ctx context.Context, s Status)

// Monitor checks the targets.
type Monitor struct {
	targets []Target
	alarm   Alarm
	http    *http.Client
	now     func() time.Time

	mu       sync.RWMutex
	statuses map[string]Status
	failures map[string]int
}

// New builds a monitor; every service is taken as healthy until it fails.
func New(targets []Target, alarm Alarm) *Monitor {
	return &Monitor{
		targets: targets, alarm: alarm, http: &http.Client{Timeout: checkTimeout}, now: time.Now,
		statuses: map[string]Status{}, failures: map[string]int{},
	}
}

// Run checks every interval until the context is canceled.
func (m *Monitor) Run(ctx context.Context, interval time.Duration) {
	if len(m.targets) == 0 || interval <= 0 {
		return
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		m.CheckOnce(ctx)
	}
}

// Statuses lists the checked services in the configured order.
func (m *Monitor) Statuses() []Status {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]Status, 0, len(m.targets))
	for _, t := range m.targets {
		if s, ok := m.statuses[t.Name]; ok {
			out = append(out, s)
		}
	}
	return out
}

// CheckOnce asks every service once and raises the alarms.
func (m *Monitor) CheckOnce(ctx context.Context) {
	for _, t := range m.targets {
		err := m.ping(ctx, t.URL)
		if ctx.Err() != nil {
			return
		}
		if changed, status := m.record(t.Name, err); changed {
			slog.Warn("service state changed", slog.String("service", t.Name), slog.Bool("healthy", status.Healthy))
			m.alarm(ctx, status)
		}
	}
}

// record updates the state and reports whether the service went down or came back.
func (m *Monitor) record(name string, err error) (bool, Status) {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.now()
	status, known := m.statuses[name]
	if !known {
		status = Status{Name: name, Healthy: true, Since: now}
	}
	was := status.Healthy
	status.CheckedAt = now
	if err == nil {
		m.failures[name] = 0
		status.Healthy, status.Error = true, ""
	} else {
		m.failures[name]++
		status.Error = err.Error()
		status.Healthy = was && m.failures[name] < failuresToAlarm
	}
	if status.Healthy != was {
		status.Since = now
	}
	m.statuses[name] = status
	return status.Healthy != was, status
}

func (m *Monitor) ping(ctx context.Context, url string) (err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return fmt.Errorf("build request: %w", err)
	}
	res, err := m.http.Do(req)
	if err != nil {
		return fmt.Errorf("not reachable: %w", err)
	}
	defer func() {
		if closeErr := res.Body.Close(); closeErr != nil && err == nil {
			err = fmt.Errorf("close answer: %w", closeErr)
		}
	}()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("answered %d", res.StatusCode)
	}
	return nil
}
