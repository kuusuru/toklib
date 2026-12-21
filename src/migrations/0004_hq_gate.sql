-- HQ media gate state on each catalog row (Phase 4).
-- A row moves ingested -> scanning -> published | quarantined. Existing rows default to
-- published so a deploy never empties the hub: only rows ingested after this migration
-- start hidden and are published by the scanner (or an admin override).
ALTER TABLE drama_catalog ADD COLUMN hq_status TEXT NOT NULL DEFAULT 'published';
ALTER TABLE drama_catalog ADD COLUMN hq_reason TEXT NOT NULL DEFAULT '';
ALTER TABLE drama_catalog ADD COLUMN hq_checked_at INTEGER NOT NULL DEFAULT 0;
ALTER TABLE drama_catalog ADD COLUMN hq_override TEXT NOT NULL DEFAULT '';
