DROP TABLE IF EXISTS calendar_feeds;
ALTER TABLE settings DROP COLUMN IF EXISTS calendar_feed_max_detail;
ALTER TABLE settings DROP COLUMN IF EXISTS calendar_feeds_enabled;
