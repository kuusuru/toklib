-- Phase 7 analytics: read-only reporting indexes and one small guard table.
-- Additive only. Nothing here changes a payment row, a price or a money path:
-- the analytics queries only read orders (paid_at, amount_minor, plan_id) and
-- aggregate the rest of the existing tables. No card data, no provider keys.

-- Revenue and orders-by-day read paid orders in paid_at order; the index covers
-- the status filter and the range scan so a hot /admin request never sorts the
-- whole orders table.
CREATE INDEX IF NOT EXISTS idx_orders_paid_at ON orders(status, paid_at, currency, amount_minor);
-- The orders list pages newest first; status+created_at is already indexed, the
-- provider split (placeholder vs real) rides the same scan.
CREATE INDEX IF NOT EXISTS idx_orders_provider ON orders(provider, status, paid_at);

-- Users: sign-ups by day and profiles kids/normal are counted over these two.
CREATE INDEX IF NOT EXISTS idx_users_created ON users(created_at);
CREATE INDEX IF NOT EXISTS idx_profiles_kids ON profiles(is_kids, created_at);

-- Activity: plays by day and top dramas by plays over a date range. idx_play_events_time
-- already covers the range; the drama-leading index covers the per-drama top list.
CREATE INDEX IF NOT EXISTS idx_play_events_drama_time ON play_events(drama_id, played_at);
-- progress is rebuilt with a profile_id key by migrateProfileScope after the
-- migrations run, so its profile index is created there, not here. Sessions
-- already carry profile_id; a live-session count reads it against expires_at.
CREATE INDEX IF NOT EXISTS idx_sessions_profile_live ON sessions(profile_id, expires_at);

-- One row per cached analytics payload (the admin dashboard reads these inside the
-- request). The cache is keyed by a short payload name such as "revenue:v1:2026-12-23",
-- holds the JSON body and is refreshed on write or after its expiry.
CREATE TABLE IF NOT EXISTS admin_analytics_cache (
  cache_key TEXT PRIMARY KEY CHECK (length(cache_key) BETWEEN 1 AND 120),
  payload TEXT NOT NULL CHECK (json_valid(payload)),
  computed_at INTEGER NOT NULL CHECK (computed_at >= 0),
  expires_at INTEGER NOT NULL CHECK (expires_at >= computed_at)
);
CREATE INDEX IF NOT EXISTS idx_admin_analytics_expiry ON admin_analytics_cache(expires_at);
