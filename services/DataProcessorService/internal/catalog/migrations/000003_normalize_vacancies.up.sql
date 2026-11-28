ALTER TABLE vacancies
    ADD COLUMN IF NOT EXISTS source          TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS city            TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS salary_min      INT NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS salary_max      INT NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS experience      TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS work_format     TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS skills          TEXT[] NOT NULL DEFAULT '{}',
    ADD COLUMN IF NOT EXISTS category        TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS status          TEXT NOT NULL DEFAULT 'active'
        CHECK (status IN ('active', 'archived', 'hidden')),
    ADD COLUMN IF NOT EXISTS dedup_hash      TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS manually_edited BOOLEAN NOT NULL DEFAULT FALSE,
    ADD COLUMN IF NOT EXISTS last_seen_at    TIMESTAMPTZ NOT NULL DEFAULT NOW();

-- "simple" does no stemming, which suits a mix of Ukrainian and English. The title weighs the most.
ALTER TABLE vacancies ADD COLUMN IF NOT EXISTS search_vector tsvector;

CREATE OR REPLACE FUNCTION vacancies_search_vector() RETURNS trigger AS $$
BEGIN
    NEW.search_vector :=
        setweight(to_tsvector('simple', COALESCE(NEW.title, '')), 'A') ||
        setweight(to_tsvector('simple', array_to_string(NEW.skills, ' ') || ' ' || COALESCE(NEW.company, '')), 'B') ||
        setweight(to_tsvector('simple', COALESCE(NEW.requirements, '') || ' ' || COALESCE(NEW.description, '')), 'C');
    RETURN NEW;
END
$$ LANGUAGE plpgsql;

DROP TRIGGER IF EXISTS trg_vacancies_search_vector ON vacancies;
CREATE TRIGGER trg_vacancies_search_vector BEFORE INSERT OR UPDATE ON vacancies
    FOR EACH ROW EXECUTE FUNCTION vacancies_search_vector();

UPDATE vacancies SET title = title WHERE search_vector IS NULL;

CREATE INDEX IF NOT EXISTS idx_vacancies_search ON vacancies USING GIN (search_vector);
CREATE INDEX IF NOT EXISTS idx_vacancies_skills ON vacancies USING GIN (skills);
CREATE INDEX IF NOT EXISTS idx_vacancies_dedup ON vacancies (dedup_hash) WHERE dedup_hash <> '';
CREATE INDEX IF NOT EXISTS idx_vacancies_status_created ON vacancies (status, created_at DESC);

CREATE TABLE IF NOT EXISTS vacancy_history (
    id         BIGSERIAL PRIMARY KEY,
    vacancy_id BIGINT NOT NULL REFERENCES vacancies (id) ON DELETE CASCADE,
    actor      TEXT NOT NULL,
    snapshot   JSONB NOT NULL,
    changed_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_vacancy_history_vacancy ON vacancy_history (vacancy_id, changed_at DESC);
