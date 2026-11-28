package resilience

import (
	"testing"
	"time"
)

func TestBreaker(t *testing.T) {
	now := time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC)
	b := NewBreaker(Defaults(), func() time.Time { return now })
	record := func(failed, ok int) {
		for range failed {
			b.Record(true)
		}
		for range ok {
			b.Record(false)
		}
	}
	paused := func() bool { _, p := b.Paused(); return p }

	record(9, 0)
	if paused() {
		t.Fatal("too few samples to judge")
	}
	now = now.Add(6 * time.Minute)
	record(0, 3)
	record(7, 0)
	if paused() {
		t.Fatal("exactly 70% is allowed, and old failures left the window")
	}
	record(1, 0)
	if !paused() {
		t.Fatal("more than 70% must pause")
	}
	now = now.Add(5*time.Minute + time.Second)
	if paused() {
		t.Fatal("the pause ends")
	}
	record(1, 0)
	if paused() {
		t.Fatal("the source is judged afresh after a pause")
	}
}
