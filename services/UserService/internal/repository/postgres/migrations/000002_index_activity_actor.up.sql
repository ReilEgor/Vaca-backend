-- The activity of a manager is what they did, not only what happened to them.
CREATE INDEX IF NOT EXISTS idx_user_activity_actor ON user_activity (actor_id, created_at DESC);
