// Package resilience pauses a scraper whose source keeps failing.
package resilience

import (
	"sync"
	"time"
)

// Settings of the breaker; the defaults follow ТЗ 4.1.3.4: more than 70% errors within 5 minutes.
type Settings struct {
	Window     time.Duration
	Pause      time.Duration
	MaxRatio   float64
	MinSamples int
}

// Defaults returns the settings of the requirement.
func Defaults() Settings {
	return Settings{Window: 5 * time.Minute, Pause: 5 * time.Minute, MaxRatio: 0.7, MinSamples: 10}
}

type outcome struct {
	at     time.Time
	failed bool
}

// Breaker keeps a sliding window of outcomes and is safe for concurrent use.
type Breaker struct {
	mu          sync.Mutex
	settings    Settings
	now         func() time.Time
	outcomes    []outcome
	pausedUntil time.Time
}

// NewBreaker builds a breaker; now is the clock.
func NewBreaker(s Settings, now func() time.Time) *Breaker {
	return &Breaker{settings: s, now: now}
}

// Record adds the result of one request or parse and opens the breaker when the error share is too high.
func (b *Breaker) Record(failed bool) {
	b.mu.Lock()
	defer b.mu.Unlock()

	now := b.now()
	b.outcomes = append(b.outcomes, outcome{at: now, failed: failed})
	cut := 0
	for cut < len(b.outcomes) && now.Sub(b.outcomes[cut].at) > b.settings.Window {
		cut++
	}
	b.outcomes = b.outcomes[cut:]

	if len(b.outcomes) < b.settings.MinSamples {
		return
	}
	failures := 0
	for _, o := range b.outcomes {
		if o.failed {
			failures++
		}
	}
	if float64(failures)/float64(len(b.outcomes)) > b.settings.MaxRatio {
		b.pausedUntil = now.Add(b.settings.Pause)
		b.outcomes = nil // after the pause the source is judged afresh
	}
}

// Paused reports whether the source is suspended and until when.
func (b *Breaker) Paused() (time.Time, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.pausedUntil, b.now().Before(b.pausedUntil)
}
