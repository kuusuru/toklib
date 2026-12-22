-- Local access grants checked before a signed playback link is issued (V3).
-- Rows are additive and expire; no card data and no provider ids live here.
CREATE TABLE IF NOT EXISTS entitlements (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  user_id INTEGER NOT NULL,
  profile_id INTEGER NOT NULL DEFAULT 0,
  kind TEXT NOT NULL,
  drama_id TEXT NOT NULL DEFAULT '',
  expires_at INTEGER NOT NULL DEFAULT 0,
  created_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_entitlements_profile ON entitlements(profile_id, drama_id, expires_at);
CREATE INDEX IF NOT EXISTS idx_entitlements_user ON entitlements(user_id, expires_at);
