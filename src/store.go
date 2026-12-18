package main

import (
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	_ "modernc.org/sqlite"
)

type Store struct{ db *sql.DB }

const storeSchema = `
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
CREATE INDEX IF NOT EXISTS idx_drama_catalog_title ON drama_catalog(title);`

func OpenStore(path string) (*Store, error) {
	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if _, err = db.Exec(storeSchema); err != nil {
		db.Close()
		return nil, err
	}
	// Forward migration for stores created before per-row browser cookies were persisted.
	_, _ = db.Exec(`ALTER TABLE media ADD COLUMN cookie TEXT NOT NULL DEFAULT ''`)
	_, _ = db.Exec(`ALTER TABLE drama_catalog ADD COLUMN release_at INTEGER NOT NULL DEFAULT 0`)
	_, _ = db.Exec(`ALTER TABLE drama_catalog ADD COLUMN episodes INTEGER NOT NULL DEFAULT 0`)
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
	return &Store{db: db}, nil
}

func (s *Store) Close() error { return s.db.Close() }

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
	return err
}

func (s *Store) CacheGet(key string, dst any) (time.Time, bool, bool, error) {
	var data string
	var fa, ea int64
	err := s.db.QueryRow(`SELECT data,fetched_at,expires_at FROM cache WHERE key=?`, key).Scan(&data, &fa, &ea)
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
	err := s.db.QueryRow(`SELECT key,url,kind,content_type,video_id,cookie FROM media WHERE key=?`, key).Scan(&p.Key, &p.URL, &p.Kind, &p.ContentType, &p.VideoID, &p.Cookie)
	if errors.Is(err, sql.ErrNoRows) {
		return p, false, nil
	}
	return p, err == nil, err
}

func (s *Store) ProgressPut(p Progress) error {
	_, err := s.db.Exec(`INSERT INTO progress(video_id,handle,caption,cover,series_id,part,position_ms,duration_ms,updated_at) VALUES(?,?,?,?,?,?,?,?,?)
		ON CONFLICT(video_id) DO UPDATE SET handle=excluded.handle,caption=excluded.caption,cover=excluded.cover,series_id=excluded.series_id,
		part=excluded.part,position_ms=excluded.position_ms,duration_ms=excluded.duration_ms,updated_at=excluded.updated_at`,
		p.VideoID, p.Handle, p.Caption, p.Cover, p.SeriesID, p.Part, p.PositionMs, p.DurationMs, time.Now().Unix())
	return err
}

// ProgressGet returns the saved playback position for one episode, if any.
func (s *Store) ProgressGet(videoID string) (Progress, bool, error) {
	var p Progress
	err := s.db.QueryRow(`SELECT video_id,handle,caption,cover,series_id,part,position_ms,duration_ms,updated_at FROM progress WHERE video_id=?`, videoID).
		Scan(&p.VideoID, &p.Handle, &p.Caption, &p.Cover, &p.SeriesID, &p.Part, &p.PositionMs, &p.DurationMs, &p.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return p, false, nil
	}
	return p, err == nil, err
}

func (s *Store) ProgressList(limit int) ([]Progress, error) {
	if limit <= 0 {
		limit = 20
	}
	rows, err := s.db.Query(`SELECT video_id,handle,caption,cover,series_id,part,position_ms,duration_ms,updated_at FROM progress ORDER BY updated_at DESC LIMIT ?`, limit)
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

func (s *Store) BookmarkToggle(b Bookmark) (bool, error) {
	res, err := s.db.Exec(`DELETE FROM bookmarks WHERE kind=? AND key=?`, b.Kind, b.Key)
	if err != nil {
		return false, err
	}
	if n, _ := res.RowsAffected(); n > 0 {
		return false, nil
	}
	_, err = s.db.Exec(`INSERT INTO bookmarks(kind,key,label,subtitle,created_at) VALUES(?,?,?,?,?)`, b.Kind, b.Key, b.Label, b.Subtitle, time.Now().Unix())
	return err == nil, err
}

func (s *Store) BookmarkList() ([]Bookmark, error) {
	rows, err := s.db.Query(`SELECT kind,key,label,subtitle,created_at FROM bookmarks ORDER BY created_at DESC LIMIT 100`)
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
