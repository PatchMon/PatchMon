CREATE TABLE IF NOT EXISTS license_pool_usage (
    limit_key TEXT PRIMARY KEY,
    included INTEGER,
    used INTEGER NOT NULL,
    reset_at TIMESTAMP(3),
    reported_at TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP
);
