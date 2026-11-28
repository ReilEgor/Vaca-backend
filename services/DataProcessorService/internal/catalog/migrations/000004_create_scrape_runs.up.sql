CREATE TABLE IF NOT EXISTS scrape_runs (
    id              UUID PRIMARY KEY,
    task_id         UUID NOT NULL,
    source          TEXT NOT NULL,
    keywords        TEXT[] NOT NULL DEFAULT '{}',
    status          TEXT NOT NULL,
    requests        INT NOT NULL DEFAULT 0,
    failed_requests INT NOT NULL DEFAULT 0,
    parse_errors    INT NOT NULL DEFAULT 0,
    found           INT NOT NULL DEFAULT 0,
    errors          TEXT[] NOT NULL DEFAULT '{}',
    started_at      TIMESTAMPTZ NOT NULL,
    finished_at     TIMESTAMPTZ NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_scrape_runs_started ON scrape_runs (started_at DESC);
