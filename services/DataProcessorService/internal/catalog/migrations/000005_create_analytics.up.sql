-- The aggregation rules the administrator sets (ТЗ 4.1.7.3); the table holds exactly one row.
CREATE TABLE IF NOT EXISTS analytics_rules (
    id               BOOLEAN PRIMARY KEY DEFAULT TRUE CHECK (id),
    min_sample       INT NOT NULL DEFAULT 1,
    salary_floor     INT NOT NULL DEFAULT 100,
    salary_ceiling   INT NOT NULL DEFAULT 20000,
    excluded_sources TEXT[] NOT NULL DEFAULT '{}',
    include_archived BOOLEAN NOT NULL DEFAULT TRUE,
    refresh_minutes  INT NOT NULL DEFAULT 15,
    refreshed_at     TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

INSERT INTO analytics_rules DEFAULT VALUES ON CONFLICT DO NOTHING;

-- What the statistics are computed from. It is recalculated on a schedule (ТЗ 4.1.7.4). A salary is the
-- middle of the published range; one outside the bounds of the rules is not counted.
CREATE MATERIALIZED VIEW IF NOT EXISTS analytics_vacancies AS
SELECT v.id, v.created_at, v.skills, v.experience, v.city, v.work_format, v.company, v.source,
       CASE WHEN v.salary_max > 0
             AND (v.salary_min + v.salary_max) / 2.0 BETWEEN r.salary_floor AND r.salary_ceiling
            THEN (v.salary_min + v.salary_max) / 2.0 END AS salary
FROM vacancies v CROSS JOIN analytics_rules r
WHERE v.status <> 'hidden'
  AND (r.include_archived OR v.status = 'active')
  AND NOT v.source = ANY (r.excluded_sources);

-- A unique index lets the view be refreshed without blocking the readers.
CREATE UNIQUE INDEX IF NOT EXISTS idx_analytics_vacancies_id ON analytics_vacancies (id);
