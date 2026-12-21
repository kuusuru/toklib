-- Cold archive ledger and permanent upstream metadata snapshots.
-- Written by the Telegram archive sweep (cold-archive branch); IF NOT EXISTS keeps this
-- idempotent on a store that already gained the tables from an earlier build.
CREATE TABLE IF NOT EXISTS metadata_snapshot (
  key TEXT NOT NULL,
  sha256 TEXT NOT NULL,
  data TEXT NOT NULL,
  fetched_at INTEGER NOT NULL,
  PRIMARY KEY (key, sha256)
);
CREATE INDEX IF NOT EXISTS idx_metadata_snapshot_key ON metadata_snapshot(key, fetched_at);
CREATE TABLE IF NOT EXISTS cold_archive (
  episode_id TEXT PRIMARY KEY,
  drama_id TEXT NOT NULL DEFAULT '',
  status TEXT NOT NULL DEFAULT 'pending',
  bytes INTEGER NOT NULL DEFAULT 0,
  attempts INTEGER NOT NULL DEFAULT 0,
  last_error TEXT NOT NULL DEFAULT '',
  updated_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_cold_archive_drama ON cold_archive(drama_id, status);
CREATE TABLE IF NOT EXISTS cold_archive_drama (
  drama_id TEXT PRIMARY KEY,
  episodes INTEGER NOT NULL DEFAULT 0,
  done INTEGER NOT NULL DEFAULT 0,
  last_swept_at INTEGER NOT NULL DEFAULT 0,
  updated_at INTEGER NOT NULL
);
