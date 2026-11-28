package pkg

import (
	"time"

	"github.com/google/uuid"
)

// RabbitMQRunQueue carries the journal entries of the scrapers.
const RabbitMQRunQueue = "scraper_runs_queue"

// Outcomes of a scraper run.
const (
	RunOK      = "ok"
	RunPartial = "partial"
	RunFailed  = "failed"
	RunPaused  = "paused"
)

// ScrapeRun is one entry of the scraper journal.
type ScrapeRun struct {
	ID             uuid.UUID `json:"id"`
	TaskID         uuid.UUID `json:"task_id"`
	Source         string    `json:"source"`
	Keywords       []string  `json:"keywords"`
	Status         string    `json:"status"`
	Requests       int       `json:"requests"`
	FailedRequests int       `json:"failed_requests"`
	ParseErrors    int       `json:"parse_errors"`
	Found          int       `json:"found"`
	Errors         []string  `json:"errors"`
	StartedAt      time.Time `json:"started_at"`
	FinishedAt     time.Time `json:"finished_at"`
}
