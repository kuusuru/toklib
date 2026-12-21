-- Likes and user-made lists (Phase 3 social layer).
-- Additive only: no existing table is touched.
CREATE TABLE IF NOT EXISTS drama_likes (
  profile_id INTEGER NOT NULL,
  drama_id TEXT NOT NULL,
  created_at INTEGER NOT NULL,
  PRIMARY KEY (profile_id, drama_id)
);
CREATE INDEX IF NOT EXISTS idx_drama_likes_drama ON drama_likes(drama_id);
CREATE TABLE IF NOT EXISTS playlists (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  profile_id INTEGER NOT NULL,
  name TEXT NOT NULL,
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_playlists_profile ON playlists(profile_id);
CREATE TABLE IF NOT EXISTS playlist_items (
  playlist_id INTEGER NOT NULL,
  drama_id TEXT NOT NULL,
  added_at INTEGER NOT NULL,
  PRIMARY KEY (playlist_id, drama_id)
);
CREATE INDEX IF NOT EXISTS idx_playlist_items_drama ON playlist_items(drama_id);
