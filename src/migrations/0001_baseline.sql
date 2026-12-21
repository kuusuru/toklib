CREATE TABLE IF NOT EXISTS cache (key TEXT PRIMARY KEY, data TEXT NOT NULL, fetched_at INTEGER NOT NULL, expires_at INTEGER NOT NULL);
CREATE TABLE IF NOT EXISTS media (key TEXT PRIMARY KEY, url TEXT NOT NULL, kind TEXT NOT NULL, content_type TEXT NOT NULL DEFAULT '', video_id TEXT NOT NULL DEFAULT '', cookie TEXT NOT NULL DEFAULT '', fetched_at INTEGER NOT NULL);
CREATE TABLE IF NOT EXISTS progress (video_id TEXT PRIMARY KEY, handle TEXT NOT NULL DEFAULT '', caption TEXT NOT NULL DEFAULT '', cover TEXT NOT NULL DEFAULT '', series_id TEXT NOT NULL DEFAULT '', part INTEGER NOT NULL DEFAULT 0, position_ms INTEGER NOT NULL, duration_ms INTEGER NOT NULL, updated_at INTEGER NOT NULL);
CREATE TABLE IF NOT EXISTS bookmarks (kind TEXT NOT NULL, key TEXT NOT NULL, label TEXT NOT NULL, subtitle TEXT NOT NULL DEFAULT '', created_at INTEGER NOT NULL, PRIMARY KEY (kind, key));
CREATE TABLE IF NOT EXISTS drama_catalog (
  id TEXT PRIMARY KEY,
  title TEXT NOT NULL DEFAULT '',
  data TEXT NOT NULL,
  sources TEXT NOT NULL DEFAULT '',
  rank INTEGER NOT NULL DEFAULT 0,
  views INTEGER NOT NULL DEFAULT 0,
  limited_free INTEGER NOT NULL DEFAULT 0,
  label_hot INTEGER NOT NULL DEFAULT 0,
  label_new INTEGER NOT NULL DEFAULT 0,
  first_seen INTEGER NOT NULL,
  last_seen INTEGER NOT NULL,
  updated_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_drama_catalog_rank ON drama_catalog(rank);
CREATE INDEX IF NOT EXISTS idx_drama_catalog_views ON drama_catalog(views);
CREATE INDEX IF NOT EXISTS idx_drama_catalog_title ON drama_catalog(title);
CREATE TABLE IF NOT EXISTS users (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  clerk_id TEXT NOT NULL UNIQUE,
  role TEXT NOT NULL DEFAULT 'user',
  created_at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS profiles (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  user_id INTEGER NOT NULL,
  name TEXT NOT NULL DEFAULT '',
  avatar TEXT NOT NULL DEFAULT '',
  is_kids INTEGER NOT NULL DEFAULT 0,
  created_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_profiles_user ON profiles(user_id);
CREATE TABLE IF NOT EXISTS reviews (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  profile_id INTEGER NOT NULL,
  drama_id TEXT NOT NULL,
  rating INTEGER NOT NULL CHECK(rating BETWEEN 1 AND 5),
  body TEXT NOT NULL DEFAULT '',
  status TEXT NOT NULL DEFAULT 'pending' CHECK(status IN ('pending','approved','rejected')),
  moderated_by TEXT NOT NULL DEFAULT '',
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL,
  UNIQUE(profile_id, drama_id)
);
CREATE INDEX IF NOT EXISTS idx_reviews_drama_status ON reviews(drama_id, status);
CREATE INDEX IF NOT EXISTS idx_reviews_status ON reviews(status);
CREATE TABLE IF NOT EXISTS profile_genres (
  profile_id INTEGER NOT NULL,
  genre_id INTEGER NOT NULL,
  PRIMARY KEY (profile_id, genre_id)
);
CREATE TABLE IF NOT EXISTS genres (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  slug TEXT NOT NULL UNIQUE,
  name TEXT NOT NULL,
  merged_into INTEGER NOT NULL DEFAULT 0,
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS drama_genres (
  drama_id TEXT NOT NULL,
  genre_id INTEGER NOT NULL,
  source TEXT NOT NULL DEFAULT 'theme',
  PRIMARY KEY (drama_id, genre_id)
);
CREATE INDEX IF NOT EXISTS idx_drama_genres_genre ON drama_genres(genre_id);
CREATE TABLE IF NOT EXISTS play_events (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  drama_id TEXT NOT NULL,
  video_id TEXT NOT NULL,
  played_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_play_events_drama ON play_events(drama_id, played_at);
CREATE INDEX IF NOT EXISTS idx_play_events_time ON play_events(played_at);
CREATE VIRTUAL TABLE IF NOT EXISTS drama_fts USING fts5(id UNINDEXED, title, synopsis, tags, tokenize='unicode61 remove_diacritics 2');
CREATE TABLE IF NOT EXISTS admin_settings (
  key TEXT PRIMARY KEY,
  value TEXT NOT NULL,
  updated_at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS sessions (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  token_hash TEXT NOT NULL UNIQUE,
  user_id INTEGER NOT NULL,
  profile_id INTEGER NOT NULL DEFAULT 0,
  created_at INTEGER NOT NULL,
  expires_at INTEGER NOT NULL,
  revoked_at INTEGER NOT NULL DEFAULT 0,
  user_agent TEXT NOT NULL DEFAULT '',
  ip TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_sessions_expires ON sessions(expires_at);
