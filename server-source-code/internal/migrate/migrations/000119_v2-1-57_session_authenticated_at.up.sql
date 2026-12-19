ALTER TABLE user_sessions ADD COLUMN IF NOT EXISTS authenticated_at TIMESTAMP(3);
