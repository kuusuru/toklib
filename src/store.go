package main

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

type Store struct {
	// db is the writer pool: exactly one connection, so writes serialize in Go instead
	// of fighting for the SQLite write lock and returning SQLITE_BUSY.
	db *sql.DB
	// rdb is the read pool: several connections, so a long write transaction (archive
	// sweep, metadata snapshot, backfill) never queues a player or profile read behind it.
	// It is nil for an in-memory store, where a second pool would be a second database.
	rdb  *sql.DB
	path string
}

// Pool sizes and per-connection SQLite settings. The writer must stay at one connection:
// SQLite allows one writer at a time, and a queue in Go gives every write the full
// busy_timeout instead of an immediate SQLITE_BUSY.
const (
	storeWriterConns = 1
	storeReaderConns = 4
	// cache_size is negative, which SQLite reads as KiB: 20 MiB for the writer (it holds
	// page cache across a transaction) and 8 MiB per reader (4 readers = 32 MiB).
	storeWriterCacheKiB = -20000
	storeReaderCacheKiB = -8000
)

// storeDSN builds the per-connection pragmas. busy_timeout, synchronous, foreign_keys and
// cache_size are per connection, so they must be in the DSN: a pool would otherwise get
// them only on the first connection. journal_mode is persistent in the file and is set on
// the writer only, since a read connection must never try to change it mid-write.
func storeDSN(path string, writer bool) string {
	pragmas := []string{"_pragma=busy_timeout(5000)", "_pragma=synchronous(NORMAL)", "_pragma=foreign_keys(ON)"}
	if writer {
		pragmas = append(pragmas, "_pragma=journal_mode(WAL)", fmt.Sprintf("_pragma=cache_size(%d)", storeWriterCacheKiB))
	} else {
		// query_only is the second half of the single-writer rule: a read pool that
		// cannot write makes a mistaken write through reader() fail loudly instead of
		// silently bypassing the writer queue.
		pragmas = append(pragmas, "_pragma=query_only(1)", fmt.Sprintf("_pragma=cache_size(%d)", storeReaderCacheKiB))
	}
	return "file:" + path + "?" + strings.Join(pragmas, "&")
}

// inMemoryStore reports whether a path is a private in-memory database, which cannot be
// split across two pools.
func inMemoryStore(path string) bool {
	return path == "" || path == ":memory:" || strings.Contains(path, "mode=memory")
}

func openStorePool(path string, maxConns int, writer bool) (*sql.DB, error) {
	db, err := sql.Open("sqlite", storeDSN(path, writer))
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(maxConns)
	db.SetMaxIdleConns(maxConns)
	return db, nil
}

// reader is the pool for read-only queries.
func (s *Store) reader() *sql.DB {
	if s != nil && s.rdb != nil {
		return s.rdb
	}
	return s.db
}

func OpenStore(path string) (*Store, error) {
	db, err := openStorePool(path, storeWriterConns, true)
	if err != nil {
		return nil, err
	}
	st := &Store{db: db, path: path}
	if _, err := migrateStore(db); err != nil {
		db.Close()
		return nil, err
	}
	if !inMemoryStore(path) {
		rdb, err := openStorePool(path, storeReaderConns, false)
		if err != nil {
			db.Close()
			return nil, err
		}
		st.rdb = rdb
	}
	// Phase 2: progress and watchlist become per-profile. Existing rows stay on the
	// legacy profile 0, so an unauthenticated install keeps its data untouched.
	if err := migrateProfileScope(db); err != nil {
		db.Close()
		return nil, err
	}
	// Forward migration for stores created before per-row browser cookies were persisted.
	_, _ = db.Exec(`ALTER TABLE media ADD COLUMN cookie TEXT NOT NULL DEFAULT ''`)
	_, _ = db.Exec(`ALTER TABLE drama_catalog ADD COLUMN release_at INTEGER NOT NULL DEFAULT 0`)
	_, _ = db.Exec(`ALTER TABLE drama_catalog ADD COLUMN episodes INTEGER NOT NULL DEFAULT 0`)
	_, _ = db.Exec(`ALTER TABLE drama_catalog ADD COLUMN title_en TEXT NOT NULL DEFAULT ''`)
	_, _ = db.Exec(`ALTER TABLE drama_catalog ADD COLUMN description_en TEXT NOT NULL DEFAULT ''`)
	_, _ = db.Exec(`ALTER TABLE drama_catalog ADD COLUMN source_lang TEXT NOT NULL DEFAULT ''`)
	_, _ = db.Exec(`ALTER TABLE drama_catalog ADD COLUMN translated_hash TEXT NOT NULL DEFAULT ''`)
	_, _ = db.Exec(`ALTER TABLE drama_catalog ADD COLUMN translated_at INTEGER NOT NULL DEFAULT 0`)
	_, _ = db.Exec(`ALTER TABLE drama_catalog ADD COLUMN translate_attempts INTEGER NOT NULL DEFAULT 0`)
	_, _ = db.Exec(`ALTER TABLE drama_catalog ADD COLUMN translate_next_at INTEGER NOT NULL DEFAULT 0`)
	_, _ = db.Exec(`CREATE INDEX IF NOT EXISTS idx_drama_catalog_translated_at ON drama_catalog(translated_at)`)
	// Phase 7: active users read saved progress by profile and last-seen time. The
	// index belongs here because migrateProfileScope rebuilds the table with a
	// profile_id key after the migrations run.
	_, _ = db.Exec(`CREATE INDEX IF NOT EXISTS idx_progress_profile_time ON progress(profile_id, updated_at)`)
	// Shelf ordering indexes, created after the column migrations because two of them
	// reference migrated columns (release_at, episodes). Each matches one HomeData query
	// exactly, so SQLite can read the shelf in order instead of scanning every catalog
	// row and sorting in a temp B-tree. Additive and idempotent: IF NOT EXISTS, no data
	// is rewritten, and an older store just gains the indexes on its next open.
	_, _ = db.Exec(`CREATE INDEX IF NOT EXISTS idx_drama_catalog_sample_order ON drama_catalog((CASE WHEN rank>0 THEN 0 ELSE 1 END), rank, views DESC, id)`)
	_, _ = db.Exec(`CREATE INDEX IF NOT EXISTS idx_drama_catalog_new_order ON drama_catalog((CASE WHEN release_at>0 THEN release_at ELSE first_seen END) DESC, id)`)
	_, _ = db.Exec(`CREATE INDEX IF NOT EXISTS idx_drama_catalog_century ON drama_catalog(episodes DESC, views DESC, id)`)
	// Backfill the episode count from the stored drama JSON so rows written before the column
	// existed still reach the Century shelf. Only rows with no count yet are read.
	type pendingCount struct {
		id    string
		count int
	}
	var pending []pendingCount
	rows, qerr := db.Query(`SELECT id,data FROM drama_catalog WHERE episodes=0`)
	if qerr == nil {
		for rows.Next() {
			var id, data string
			if err := rows.Scan(&id, &data); err != nil {
				continue
			}
			var d Drama
			if json.Unmarshal([]byte(data), &d) == nil && d.NumVideos > 0 {
				pending = append(pending, pendingCount{id: id, count: d.NumVideos})
			}
		}
		rows.Close()
	}
	for _, p := range pending {
		_, _ = db.Exec(`UPDATE drama_catalog SET episodes=? WHERE id=?`, p.count, p.id)
	}
	// Backfill the full-text index once for catalogs written before it existed.
	var ftsRows int
	if err := db.QueryRow(`SELECT COUNT(*) FROM drama_fts`).Scan(&ftsRows); err == nil && ftsRows == 0 {
		type staged struct{ id, data string }
		var all []staged
		if rows, err := db.Query(`SELECT id,data FROM drama_catalog`); err == nil {
			for rows.Next() {
				var st staged
				if err := rows.Scan(&st.id, &st.data); err != nil {
					continue
				}
				all = append(all, st)
			}
			rows.Close()
		}
		if len(all) > 0 {
			if tx, err := db.Begin(); err == nil {
				for _, st := range all {
					var d Drama
					if json.Unmarshal([]byte(st.data), &d) == nil {
						d.ID = st.id
						_, _ = tx.Exec(`INSERT INTO drama_fts(id,title,synopsis,tags) VALUES(?,?,?,?)`, d.ID, CleanText(d.Title, 200), CleanText(d.Description, 2000), ftsTags(d))
					}
				}
				_ = tx.Commit()
			}
		}
	}
	// Backfill browse genres once for catalogs written before the genre tables existed.
	// Later drama upserts keep their genre rows in step, so this scan runs only while the
	// genre table is still empty.
	var genreRows int
	if err := db.QueryRow(`SELECT COUNT(*) FROM genres`).Scan(&genreRows); err == nil && genreRows == 0 {
		type staged struct{ id, data string }
		var all []staged
		if rows, err := db.Query(`SELECT id,data FROM drama_catalog`); err == nil {
			for rows.Next() {
				var st staged
				if err := rows.Scan(&st.id, &st.data); err != nil {
					continue
				}
				all = append(all, st)
			}
			rows.Close()
		}
		if len(all) > 0 {
			if tx, err := db.Begin(); err == nil {
				for _, st := range all {
					var d Drama
					if json.Unmarshal([]byte(st.data), &d) == nil {
						d.ID = st.id
						_ = syncDramaGenresTx(tx, d)
					}
				}
				_ = tx.Commit()
			}
		}
	}
	// Seed the first help/legal content release once per database. An admin who
	// later deletes a topic or page is not overruled on the next restart.
	if err := st.EnsureContentDefaults(); err != nil {
		db.Close()
		return nil, err
	}
	return st, nil
}

func (s *Store) Close() error {
	var rerr error
	if s.rdb != nil {
		rerr = s.rdb.Close()
	}
	if err := s.db.Close(); err != nil {
		return err
	}
	return rerr
}

// CachePut stores only successful, classified-good extractions (never soft-blocks).
func (s *Store) CachePut(key string, v any, ttl time.Duration) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	now := time.Now()
	_, err = s.db.Exec(`INSERT INTO cache(key,data,fetched_at,expires_at) VALUES(?,?,?,?)
		ON CONFLICT(key) DO UPDATE SET data=excluded.data,fetched_at=excluded.fetched_at,expires_at=excluded.expires_at`,
		key, string(b), now.Unix(), now.Add(ttl).Unix())
	if err != nil {
		return err
	}
	// Upstream metadata also goes to the permanent snapshot: the cache expires, and a
	// drama removed from TikTok must not take its title, synopsis or episode list with it.
	if durableSnapshotKey(key) {
		return s.SnapshotPut(key, b, now)
	}
	return nil
}

// durableSnapshotKey reports whether a cache key holds upstream metadata worth keeping
// forever. Feed, catalog-state and session keys can be rebuilt, so they are excluded.
func durableSnapshotKey(key string) bool {
	for _, prefix := range []string{"video:", "series:", "creator:", "episodes:", "drama:"} {
		if strings.HasPrefix(key, prefix) {
			return true
		}
	}
	return false
}

// snapshotKeepVersions bounds the snapshot per key: enough history to see a change,
// small enough that a frequently re-resolved drama cannot grow the DB without limit.
const snapshotKeepVersions = 20

// SnapshotPut appends one upstream payload to the permanent snapshot, deduplicated by
// content hash (an unchanged payload is stored once) and pruned to the newest versions.
func (s *Store) SnapshotPut(key string, payload []byte, at time.Time) error {
	sum := sha256.Sum256(payload)
	if _, err := s.db.Exec(`INSERT OR IGNORE INTO metadata_snapshot(key,sha256,data,fetched_at) VALUES(?,?,?,?)`,
		key, hex.EncodeToString(sum[:]), string(payload), at.Unix()); err != nil {
		return err
	}
	_, err := s.db.Exec(`DELETE FROM metadata_snapshot WHERE key=? AND sha256 NOT IN (
		SELECT sha256 FROM metadata_snapshot WHERE key=? ORDER BY fetched_at DESC, sha256 LIMIT ?)`,
		key, key, snapshotKeepVersions)
	return err
}

// SnapshotGet returns the newest snapshot for a key, independent of the cache TTL.
func (s *Store) SnapshotGet(key string) ([]byte, time.Time, bool, error) {
	var data string
	var at int64
	err := s.db.QueryRow(`SELECT data,fetched_at FROM metadata_snapshot WHERE key=? ORDER BY fetched_at DESC, sha256 LIMIT 1`, key).Scan(&data, &at)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, time.Time{}, false, nil
	}
	if err != nil {
		return nil, time.Time{}, false, err
	}
	return []byte(data), time.Unix(at, 0), true, nil
}

// SnapshotStats reports how much upstream metadata is kept permanently.
func (s *Store) SnapshotStats() (keys, versions, bytes int64, err error) {
	err = s.db.QueryRow(`SELECT COUNT(DISTINCT key), COUNT(*), COALESCE(SUM(LENGTH(data)),0) FROM metadata_snapshot`).Scan(&keys, &versions, &bytes)
	return
}

// Archive statuses. "done" and "skipped" are terminal for the current pass; "failed" is
// retried up to maxArchiveAttempts; "locked" is a paid episode that must never be fetched.
const (
	archivePending = "pending"
	archiveDone    = "done"
	archiveSkipped = "skipped"
	archiveLocked  = "locked"
	archiveFailed  = "failed"
)

const maxArchiveAttempts = 3

// ArchiveBeginDrama records a drama's episodes in the archive ledger and returns the
// episodes still to upload: new ones, and earlier failures under the attempt cap.
func (s *Store) ArchiveBeginDrama(dramaID string, episodeIDs []string, at time.Time) ([]string, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`INSERT INTO cold_archive_drama(drama_id,episodes,last_swept_at,updated_at) VALUES(?,0,0,?)
		ON CONFLICT(drama_id) DO UPDATE SET updated_at=excluded.updated_at`, dramaID, at.Unix()); err != nil {
		return nil, err
	}
	var todo []string
	for _, id := range episodeIDs {
		if id == "" {
			continue
		}
		var status string
		var attempts int
		err := tx.QueryRow(`SELECT status,attempts FROM cold_archive WHERE episode_id=?`, id).Scan(&status, &attempts)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			if _, err := tx.Exec(`INSERT INTO cold_archive(episode_id,drama_id,status,attempts,updated_at) VALUES(?,?,?,0,?)`,
				id, dramaID, archivePending, at.Unix()); err != nil {
				return nil, err
			}
			todo = append(todo, id)
		case err != nil:
			return nil, err
		case status == archiveFailed && attempts < maxArchiveAttempts:
			if _, err := tx.Exec(`UPDATE cold_archive SET drama_id=?,status=?,updated_at=? WHERE episode_id=?`,
				dramaID, archivePending, at.Unix(), id); err != nil {
				return nil, err
			}
			todo = append(todo, id)
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return todo, nil
}

// ArchiveMark records the outcome of one episode upload.
func (s *Store) ArchiveMark(episodeID, dramaID, status string, size int64, errText string, at time.Time) error {
	if episodeID == "" || status == "" {
		return nil
	}
	_, err := s.db.Exec(`INSERT INTO cold_archive(episode_id,drama_id,status,bytes,attempts,last_error,updated_at)
		VALUES(?,?,?,?,CASE WHEN ?='failed' THEN 1 ELSE 0 END,?,?)
		ON CONFLICT(episode_id) DO UPDATE SET status=excluded.status,
			bytes=CASE WHEN excluded.bytes>0 THEN excluded.bytes ELSE cold_archive.bytes END,
			attempts=cold_archive.attempts+CASE WHEN excluded.status='failed' THEN 1 ELSE 0 END,
			last_error=excluded.last_error, updated_at=excluded.updated_at`,
		episodeID, dramaID, status, size, status, errText, at.Unix())
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`UPDATE cold_archive_drama SET
		episodes=(SELECT COUNT(*) FROM cold_archive WHERE drama_id=?),
		done=(SELECT COUNT(*) FROM cold_archive WHERE drama_id=? AND status IN (?,?,?))
		WHERE drama_id=?`, dramaID, dramaID, archiveDone, archiveSkipped, archiveLocked, dramaID)
	return err
}

// ArchivePendingCount is the number of episodes of one drama still queued or in flight.
func (s *Store) ArchivePendingCount(dramaID string) (int, error) {
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM cold_archive WHERE drama_id=? AND status=?`, dramaID, archivePending).Scan(&n)
	return n, err
}

// featuredGenreID resolves the admin featured shelf to its genre id, or 0 when the
// shelf is off or unset. It mirrors featuredShelf() in catalog.go, which is the only
// "featured" definition the hub renders.
func (s *Store) featuredGenreID() int64 {
	settings, err := s.AdminSettings()
	if err != nil || settings[featuredShelfEnabledKey] != "1" {
		return 0
	}
	slug := strings.TrimSpace(settings[featuredShelfGenreKey])
	if slug == "" {
		return 0
	}
	genre, ok, err := s.GenreBySlug(slug)
	if err != nil || !ok {
		return 0
	}
	return genre.ID
}

// IsFeaturedDrama reports whether the drama is on the featured shelf. A store hiccup
// degrades to false: featured only reorders the cold queue.
func (s *Store) IsFeaturedDrama(dramaID string) bool {
	gid := s.featuredGenreID()
	if gid == 0 || dramaID == "" {
		return false
	}
	var n int
	err := s.reader().QueryRow(`SELECT COUNT(*) FROM drama_genres WHERE drama_id=? AND genre_id=?`, dramaID, gid).Scan(&n)
	return err == nil && n > 0
}

// ArchiveNextDrama returns the next drama for the archive sweep, in cold priority order:
// play_count_7d descending (plays recorded in play_events in the last seven days, 0 when
// none), then featured first, then least recently swept (the old FIFO order, kept as the
// tiebreak so a pass still covers the whole catalog and later passes stay maintenance
// cycles), then views, then id. A drama whose episodes are all terminal (done, skipped,
// locked, or failed at the attempt cap) is skipped, so the top-played drama is not
// re-picked every pass; never-swept dramas always count as having work.
func (s *Store) ArchiveNextDrama() (string, bool, error) {
	var id string
	err := s.db.QueryRow(`SELECT c.id FROM drama_catalog c
		LEFT JOIN cold_archive_drama a ON a.drama_id=c.id
		LEFT JOIN (SELECT drama_id, COUNT(*) AS play_count_7d FROM play_events WHERE played_at>=? GROUP BY drama_id) p ON p.drama_id=c.id
		WHERE NOT (a.drama_id IS NOT NULL AND NOT EXISTS (
			SELECT 1 FROM cold_archive ca WHERE ca.drama_id=c.id
			AND (ca.status=? OR (ca.status=? AND ca.attempts<?))))
		ORDER BY COALESCE(p.play_count_7d,0) DESC,
			CASE WHEN ? > 0 AND EXISTS (SELECT 1 FROM drama_genres dg WHERE dg.drama_id=c.id AND dg.genre_id=?) THEN 0 ELSE 1 END,
			COALESCE(a.last_swept_at,0) ASC, c.views DESC, c.id ASC LIMIT 1`,
		time.Now().Add(-playWindow).Unix(), archivePending, archiveFailed, maxArchiveAttempts,
		s.featuredGenreID(), s.featuredGenreID()).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return id, true, nil
}

// ArchiveTouchDrama marks one drama as swept now, moving it to the back of the queue.
func (s *Store) ArchiveTouchDrama(dramaID string, at time.Time) error {
	_, err := s.db.Exec(`INSERT INTO cold_archive_drama(drama_id,last_swept_at,updated_at) VALUES(?,?,?)
		ON CONFLICT(drama_id) DO UPDATE SET last_swept_at=excluded.last_swept_at, updated_at=excluded.updated_at`,
		dramaID, at.Unix(), at.Unix())
	return err
}

// ArchiveSummary is a progress read for the admin surface and the log line.
type ArchiveSummary struct {
	Dramas   int64
	Episodes int64
	Done     int64
	Failed   int64
	Locked   int64
	Bytes    int64
}

func (s *Store) ArchiveSummary() (ArchiveSummary, error) {
	var a ArchiveSummary
	err := s.db.QueryRow(`SELECT
		(SELECT COUNT(*) FROM cold_archive_drama),
		COUNT(*),
		COALESCE(SUM(CASE WHEN status IN ('done','skipped','locked') THEN 1 ELSE 0 END),0),
		COALESCE(SUM(CASE WHEN status='failed' THEN 1 ELSE 0 END),0),
		COALESCE(SUM(CASE WHEN status='locked' THEN 1 ELSE 0 END),0),
		COALESCE(SUM(bytes),0) FROM cold_archive`).Scan(&a.Dramas, &a.Episodes, &a.Done, &a.Failed, &a.Locked, &a.Bytes)
	return a, err
}

func (s *Store) CacheGet(key string, dst any) (time.Time, bool, bool, error) {
	var data string
	var fa, ea int64
	err := s.reader().QueryRow(`SELECT data,fetched_at,expires_at FROM cache WHERE key=?`, key).Scan(&data, &fa, &ea)
	if errors.Is(err, sql.ErrNoRows) {
		return time.Time{}, false, false, nil
	}
	if err != nil {
		return time.Time{}, false, false, err
	}
	if err = json.Unmarshal([]byte(data), dst); err != nil {
		return time.Time{}, false, false, err
	}
	return time.Unix(fa, 0), time.Now().Unix() < ea, true, nil
}

func (s *Store) MediaPut(p ProxyStream) error {
	if p.Key == "" || p.URL == "" {
		return errors.New("media row needs key and url")
	}
	_, err := s.db.Exec(`INSERT INTO media(key,url,kind,content_type,video_id,cookie,fetched_at) VALUES(?,?,?,?,?,?,?)
		ON CONFLICT(key) DO UPDATE SET url=excluded.url,kind=excluded.kind,
		content_type=CASE WHEN excluded.content_type<>'' THEN excluded.content_type ELSE media.content_type END,
		video_id=CASE WHEN excluded.video_id<>'' THEN excluded.video_id ELSE media.video_id END,
		cookie=CASE WHEN excluded.cookie<>'' THEN excluded.cookie ELSE media.cookie END,fetched_at=excluded.fetched_at`,
		p.Key, p.URL, p.Kind, p.ContentType, p.VideoID, p.Cookie, time.Now().Unix())
	return err
}

func (s *Store) MediaGet(key string) (ProxyStream, bool, error) {
	var p ProxyStream
	err := s.reader().QueryRow(`SELECT key,url,kind,content_type,video_id,cookie FROM media WHERE key=?`, key).Scan(&p.Key, &p.URL, &p.Kind, &p.ContentType, &p.VideoID, &p.Cookie)
	if errors.Is(err, sql.ErrNoRows) {
		return p, false, nil
	}
	return p, err == nil, err
}

// ProgressPut saves a playback position. The position is monotonic: a stale or
// out-of-order save (a 5 s timeupdate, a position-0 start for the next episode
// arriving late) can never move an episode backwards, so a finished episode
// stays finished.
func (s *Store) ProgressPut(p Progress, profile ...int64) error {
	_, err := s.db.Exec(`INSERT INTO progress(profile_id,video_id,handle,caption,cover,series_id,part,position_ms,duration_ms,updated_at) VALUES(?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(profile_id,video_id) DO UPDATE SET handle=excluded.handle,caption=excluded.caption,cover=excluded.cover,series_id=excluded.series_id,
		part=excluded.part,position_ms=MAX(progress.position_ms,excluded.position_ms),
		duration_ms=CASE WHEN excluded.duration_ms>0 THEN excluded.duration_ms ELSE progress.duration_ms END,
		updated_at=CASE WHEN excluded.position_ms>=progress.position_ms THEN excluded.updated_at ELSE progress.updated_at END`,
		profileArg(profile), p.VideoID, p.Handle, p.Caption, p.Cover, p.SeriesID, p.Part, p.PositionMs, p.DurationMs, time.Now().Unix())
	return err
}

// ProgressGet returns the saved playback position for one episode, if any.
func (s *Store) ProgressGet(videoID string, profile ...int64) (Progress, bool, error) {
	var p Progress
	err := s.reader().QueryRow(`SELECT video_id,handle,caption,cover,series_id,part,position_ms,duration_ms,updated_at FROM progress WHERE profile_id=? AND video_id=?`, profileArg(profile), videoID).
		Scan(&p.VideoID, &p.Handle, &p.Caption, &p.Cover, &p.SeriesID, &p.Part, &p.PositionMs, &p.DurationMs, &p.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return p, false, nil
	}
	return p, err == nil, err
}

// ProgressDelete removes one saved history row for the active profile.
func (s *Store) ProgressDelete(profileID int64, videoID string) (bool, error) {
	res, err := s.db.Exec(`DELETE FROM progress WHERE profile_id=? AND video_id=?`, profileID, videoID)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// ProgressClear empties the active profile's watch history and returns how many
// rows it removed.
func (s *Store) ProgressClear(profileID int64) (int64, error) {
	res, err := s.db.Exec(`DELETE FROM progress WHERE profile_id=?`, profileID)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return n, nil
}

func (s *Store) ProgressList(limit int, profile ...int64) ([]Progress, error) {
	if limit <= 0 {
		limit = 20
	}
	rows, err := s.reader().Query(`SELECT video_id,handle,caption,cover,series_id,part,position_ms,duration_ms,updated_at FROM progress WHERE profile_id=? ORDER BY updated_at DESC, part DESC LIMIT ?`, profileArg(profile), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Progress
	for rows.Next() {
		var p Progress
		if err := rows.Scan(&p.VideoID, &p.Handle, &p.Caption, &p.Cover, &p.SeriesID, &p.Part, &p.PositionMs, &p.DurationMs, &p.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// ProgressListForSeries returns the saved positions for one series only, so a
// heavy watcher's history in other series cannot push this series' episodes
// out of a global recency window. Falls back to the global list when the
// series is unknown.
func (s *Store) ProgressListForSeries(seriesID string, profile ...int64) ([]Progress, error) {
	if seriesID == "" {
		return s.ProgressList(200, profile...)
	}
	rows, err := s.reader().Query(`SELECT video_id,handle,caption,cover,series_id,part,position_ms,duration_ms,updated_at FROM progress WHERE profile_id=? AND series_id=? ORDER BY updated_at DESC, part DESC LIMIT 1000`, profileArg(profile), seriesID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Progress
	for rows.Next() {
		var p Progress
		if err := rows.Scan(&p.VideoID, &p.Handle, &p.Caption, &p.Cover, &p.SeriesID, &p.Part, &p.PositionMs, &p.DurationMs, &p.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *Store) BookmarkToggle(b Bookmark, profile ...int64) (bool, error) {
	pid := profileArg(profile)
	res, err := s.db.Exec(`DELETE FROM bookmarks WHERE profile_id=? AND kind=? AND key=?`, pid, b.Kind, b.Key)
	if err != nil {
		return false, err
	}
	if n, _ := res.RowsAffected(); n > 0 {
		return false, nil
	}
	_, err = s.db.Exec(`INSERT INTO bookmarks(profile_id,kind,key,label,subtitle,created_at) VALUES(?,?,?,?,?,?)`, pid, b.Kind, b.Key, b.Label, b.Subtitle, time.Now().Unix())
	return err == nil, err
}

func (s *Store) BookmarkList(profile ...int64) ([]Bookmark, error) {
	rows, err := s.reader().Query(`SELECT kind,key,label,subtitle,created_at FROM bookmarks WHERE profile_id=? ORDER BY created_at DESC LIMIT 100`, profileArg(profile))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Bookmark
	for rows.Next() {
		var b Bookmark
		if err := rows.Scan(&b.Kind, &b.Key, &b.Label, &b.Subtitle, &b.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

// migrateProfileScope rebuilds progress and bookmarks with a profile_id in the key when
// the column is missing. Old rows land on profile 0 (the legacy anonymous profile).
func migrateProfileScope(db *sql.DB) error {
	hasCol := func(table, col string) bool {
		rows, err := db.Query(`PRAGMA table_info(` + table + `)`)
		if err != nil {
			return false
		}
		defer rows.Close()
		for rows.Next() {
			var cid, notnull, pk int
			var name, ctype string
			var dflt any
			if rows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk) == nil && name == col {
				return true
			}
		}
		return false
	}
	if !hasCol("progress", "profile_id") {
		for _, q := range []string{
			`ALTER TABLE progress RENAME TO progress_legacy`,
			`CREATE TABLE progress (profile_id INTEGER NOT NULL DEFAULT 0, video_id TEXT NOT NULL, handle TEXT NOT NULL DEFAULT '', caption TEXT NOT NULL DEFAULT '', cover TEXT NOT NULL DEFAULT '', series_id TEXT NOT NULL DEFAULT '', part INTEGER NOT NULL DEFAULT 0, position_ms INTEGER NOT NULL, duration_ms INTEGER NOT NULL, updated_at INTEGER NOT NULL, PRIMARY KEY (profile_id, video_id))`,
			`INSERT INTO progress(profile_id,video_id,handle,caption,cover,series_id,part,position_ms,duration_ms,updated_at) SELECT 0,video_id,handle,caption,cover,series_id,part,position_ms,duration_ms,updated_at FROM progress_legacy`,
			`DROP TABLE progress_legacy`,
		} {
			if _, err := db.Exec(q); err != nil {
				return err
			}
		}
	}
	if !hasCol("bookmarks", "profile_id") {
		for _, q := range []string{
			`ALTER TABLE bookmarks RENAME TO bookmarks_legacy`,
			`CREATE TABLE bookmarks (profile_id INTEGER NOT NULL DEFAULT 0, kind TEXT NOT NULL, key TEXT NOT NULL, label TEXT NOT NULL, subtitle TEXT NOT NULL DEFAULT '', created_at INTEGER NOT NULL, PRIMARY KEY (profile_id, kind, key))`,
			`INSERT INTO bookmarks(profile_id,kind,key,label,subtitle,created_at) SELECT 0,kind,key,label,subtitle,created_at FROM bookmarks_legacy`,
			`DROP TABLE bookmarks_legacy`,
		} {
			if _, err := db.Exec(q); err != nil {
				return err
			}
		}
	}
	return nil
}

// profileArg keeps the existing call sites (admin, tests, legacy) on profile 0 while the
// request paths pass the signed-in profile explicitly.
func profileArg(profile []int64) int64 {
	if len(profile) > 0 {
		return profile[0]
	}
	return 0
}

// User and profile rows for Clerk-backed sign-in (Phase 2).

type User struct {
	ID        int64
	ClerkID   string
	Role      string
	CreatedAt int64
}

type Profile struct {
	ID        int64
	UserID    int64
	Name      string
	Avatar    string
	IsKids    bool
	CreatedAt int64
}

// Initial is the first rune of the profile name, for the avatar circle.
func (p Profile) Initial() string {
	r := []rune(p.Name)
	if len(r) == 0 {
		return "?"
	}
	return string(r[0])
}

// UpsertUser records a Clerk subject on first sight and returns the row.
func (s *Store) UpsertUser(clerkID string) (User, error) {
	if _, err := s.db.Exec(`INSERT INTO users(clerk_id,role,created_at) VALUES(?, 'user', ?) ON CONFLICT(clerk_id) DO NOTHING`, clerkID, time.Now().Unix()); err != nil {
		return User{}, err
	}
	var u User
	err := s.db.QueryRow(`SELECT id,clerk_id,role,created_at FROM users WHERE clerk_id=?`, clerkID).Scan(&u.ID, &u.ClerkID, &u.Role, &u.CreatedAt)
	return u, err
}

func (s *Store) UserByClerkID(clerkID string) (User, bool, error) {
	var u User
	err := s.reader().QueryRow(`SELECT id,clerk_id,role,created_at FROM users WHERE clerk_id=?`, clerkID).Scan(&u.ID, &u.ClerkID, &u.Role, &u.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return u, false, nil
	}
	return u, err == nil, err
}

// ProfileForUser returns the profile only when it belongs to that user: the X-Profile-Id
// header is never trusted on its own.
func (s *Store) ProfileForUser(userID, profileID int64) (Profile, bool, error) {
	var p Profile
	var kids int
	err := s.reader().QueryRow(`SELECT id,user_id,name,avatar,is_kids,created_at FROM profiles WHERE id=? AND user_id=?`, profileID, userID).
		Scan(&p.ID, &p.UserID, &p.Name, &p.Avatar, &kids, &p.CreatedAt)
	p.IsKids = kids != 0
	if errors.Is(err, sql.ErrNoRows) {
		return p, false, nil
	}
	return p, err == nil, err
}

func (s *Store) ProfilesForUser(userID int64) ([]Profile, error) {
	rows, err := s.reader().Query(`SELECT id,user_id,name,avatar,is_kids,created_at FROM profiles WHERE user_id=? ORDER BY id`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Profile
	for rows.Next() {
		var p Profile
		var kids int
		if err := rows.Scan(&p.ID, &p.UserID, &p.Name, &p.Avatar, &kids, &p.CreatedAt); err != nil {
			return nil, err
		}
		p.IsKids = kids != 0
		out = append(out, p)
	}
	return out, rows.Err()
}

// AdminUsersPage returns one page of users (newest first) plus the total count.
// Limit defaults to 25 and is capped at 50; offset is clamped at zero.
func (s *Store) AdminUsersPage(limit, offset int) ([]User, int, error) {
	if limit <= 0 {
		limit = 25
	}
	if limit > 50 {
		limit = 50
	}
	if offset < 0 {
		offset = 0
	}
	var total int
	if err := s.reader().QueryRow(`SELECT COUNT(*) FROM users`).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := s.reader().Query(`SELECT id,clerk_id,role,created_at FROM users ORDER BY id DESC LIMIT ? OFFSET ?`, limit, offset)
	if err != nil {
		return nil, total, err
	}
	defer rows.Close()
	var out []User
	for rows.Next() {
		var u User
		if err := rows.Scan(&u.ID, &u.ClerkID, &u.Role, &u.CreatedAt); err != nil {
			return out, total, err
		}
		out = append(out, u)
	}
	return out, total, rows.Err()
}

// ProfilesForUsers loads profiles for many users in one query, grouped by user id.
func (s *Store) ProfilesForUsers(ids []int64) (map[int64][]Profile, error) {
	out := map[int64][]Profile{}
	if len(ids) == 0 {
		return out, nil
	}
	placeholders := make([]string, len(ids))
	args := make([]any, len(ids))
	for i, id := range ids {
		placeholders[i] = "?"
		args[i] = id
	}
	rows, err := s.reader().Query(`SELECT id,user_id,name,avatar,is_kids,created_at FROM profiles WHERE user_id IN (`+strings.Join(placeholders, ",")+`) ORDER BY user_id, id`, args...)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var p Profile
		var kids int
		if err := rows.Scan(&p.ID, &p.UserID, &p.Name, &p.Avatar, &kids, &p.CreatedAt); err != nil {
			return out, err
		}
		p.IsKids = kids != 0
		out[p.UserID] = append(out[p.UserID], p)
	}
	return out, rows.Err()
}

// AdminUsers lists every user row for the admin center, newest first.
func (s *Store) AdminUsers() ([]User, error) {
	rows, err := s.reader().Query(`SELECT id,clerk_id,role,created_at FROM users ORDER BY id DESC LIMIT 200`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []User
	for rows.Next() {
		var u User
		if err := rows.Scan(&u.ID, &u.ClerkID, &u.Role, &u.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

func (s *Store) CreateProfile(userID int64, name string) (Profile, error) {
	res, err := s.db.Exec(`INSERT INTO profiles(user_id,name,created_at) VALUES(?,?,?)`, userID, name, time.Now().Unix())
	if err != nil {
		return Profile{}, err
	}
	id, _ := res.LastInsertId()
	return Profile{ID: id, UserID: userID, Name: name}, nil
}

// CreateProfileIfUnderCap inserts a profile only while the user is under the cap, as one
// statement, so parallel requests cannot push the count past it. ok is false at the cap.
func (s *Store) CreateProfileIfUnderCap(userID int64, name string, cap int) (Profile, bool, error) {
	return s.CreateProfileWithKidsIfUnderCap(userID, name, false, cap)
}

// CreateProfileWithKidsIfUnderCap is CreateProfileIfUnderCap plus the kids flag.
// The name is validated here as well as in the handler, and the cap check stays in
// the same statement so two parallel requests cannot both pass it.
func (s *Store) CreateProfileWithKidsIfUnderCap(userID int64, name string, isKids bool, cap int) (Profile, bool, error) {
	name = CleanText(name, 20)
	if userID <= 0 || name == "" {
		return Profile{}, false, errors.New("profile needs an owner and a name")
	}
	if cap <= 0 {
		cap = maxProfilesPerUser
	}
	res, err := s.db.Exec(`INSERT INTO profiles(user_id,name,is_kids,created_at)
		SELECT ?,?,?,? WHERE (SELECT COUNT(*) FROM profiles WHERE user_id=?) < ?`,
		userID, name, boolInt(isKids), time.Now().Unix(), userID, cap)
	if err != nil {
		return Profile{}, false, err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return Profile{}, false, nil
	}
	id, _ := res.LastInsertId()
	return Profile{ID: id, UserID: userID, Name: name, IsKids: isKids}, true, nil
}

// UpdateProfile changes a profile's name and kids flag, owner-scoped: the WHERE
// clause carries the user id, so one account can never edit another's profile.
func (s *Store) UpdateProfile(userID, profileID int64, name string, isKids bool) (Profile, bool, error) {
	name = CleanText(name, 20)
	if name == "" {
		return Profile{}, false, errors.New("profile needs a name")
	}
	res, err := s.db.Exec(`UPDATE profiles SET name=?, is_kids=? WHERE id=? AND user_id=?`,
		name, boolInt(isKids), profileID, userID)
	if err != nil {
		return Profile{}, false, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return Profile{}, false, nil
	}
	p, ok, err := s.ProfileForUser(userID, profileID)
	return p, ok, err
}

// DeleteProfile removes one of the user's own profiles and its per-profile data.
// The last profile of an account is refused inside the same statement, so two
// parallel deletes can never leave an account with none.
func (s *Store) DeleteProfile(userID, profileID int64) (bool, error) {
	if userID <= 0 || profileID <= 0 {
		return false, errors.New("profile delete needs an owner and a profile")
	}
	tx, err := s.db.Begin()
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback() }()
	res, err := tx.Exec(`DELETE FROM profiles WHERE id=? AND user_id=? AND (SELECT COUNT(*) FROM profiles WHERE user_id=?) > 1`,
		profileID, userID, userID)
	if err != nil {
		return false, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return false, nil
	}
	for _, q := range []string{
		`DELETE FROM progress WHERE profile_id=?`,
		`DELETE FROM bookmarks WHERE profile_id=?`,
		`DELETE FROM reviews WHERE profile_id=?`,
		`DELETE FROM drama_likes WHERE profile_id=?`,
		`DELETE FROM profile_genres WHERE profile_id=?`,
		`DELETE FROM playlist_items WHERE playlist_id IN (SELECT id FROM playlists WHERE profile_id=?)`,
		`DELETE FROM playlists WHERE profile_id=?`,
		// Keep the support record, but detach it from a profile that no longer exists.
		`UPDATE support_tickets SET profile_id=0 WHERE profile_id=?`,
	} {
		if _, err := tx.Exec(q, profileID); err != nil {
			return false, err
		}
	}
	return true, tx.Commit()
}
