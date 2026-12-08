-- How the user wants to work: remote, hybrid, office or any (empty); the match compares it with vacancies.
ALTER TABLE user_profiles ADD COLUMN IF NOT EXISTS work_format TEXT NOT NULL DEFAULT ''
    CHECK (work_format IN ('', 'remote', 'hybrid', 'office'));
