ALTER TABLE settings ADD COLUMN IF NOT EXISTS calendar_feeds_enabled BOOLEAN NOT NULL DEFAULT true;
ALTER TABLE settings ADD COLUMN IF NOT EXISTS calendar_feed_max_detail TEXT NOT NULL DEFAULT 'minimal'
    CHECK (calendar_feed_max_detail IN ('minimal', 'full'));

CREATE TABLE IF NOT EXISTS calendar_feeds (
    id TEXT PRIMARY KEY,
    user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    name TEXT NOT NULL,
    secret_hash BYTEA NOT NULL,
    filter JSONB NOT NULL DEFAULT '{}'::jsonb CHECK (jsonb_typeof(filter) = 'object'),
    detail_level TEXT NOT NULL DEFAULT 'minimal' CHECK (detail_level IN ('minimal', 'full')),
    created_at TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
    last_fetched_at TIMESTAMP(3),
    fetch_count BIGINT NOT NULL DEFAULT 0,
    last_user_agent TEXT
);

CREATE INDEX IF NOT EXISTS calendar_feeds_user_id ON calendar_feeds (user_id);
