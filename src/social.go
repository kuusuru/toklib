package main

import (
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Likes and user-made lists are per profile, like progress and bookmarks: one profile
// never sees another's rows, and the legacy profile 0 is never served to a signed-out
// visitor (DataProfile refuses it).

// Playlist is one named list a profile made, with its item count.
type Playlist struct {
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	Count     int    `json:"count"`
	CreatedAt int64  `json:"created_at"`
	UpdatedAt int64  `json:"updated_at"`
}

const (
	maxPlaylistsPerProfile = 20
	maxPlaylistName        = 40
)

// LikeToggle flips one profile's like on a drama and returns the new state and the total.
func (s *Store) LikeToggle(profileID int64, dramaID string) (liked bool, count int64, err error) {
	res, err := s.db.Exec(`DELETE FROM drama_likes WHERE profile_id=? AND drama_id=?`, profileID, dramaID)
	if err != nil {
		return false, 0, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		if _, err := s.db.Exec(`INSERT INTO drama_likes(profile_id,drama_id,created_at) VALUES(?,?,?)`, profileID, dramaID, time.Now().Unix()); err != nil {
			return false, 0, err
		}
		liked = true
	}
	count, err = s.LikeCount(dramaID)
	return liked, count, err
}

// LikeCount is how many profiles like one drama.
func (s *Store) LikeCount(dramaID string) (int64, error) {
	var n int64
	err := s.reader().QueryRow(`SELECT COUNT(*) FROM drama_likes WHERE drama_id=?`, dramaID).Scan(&n)
	return n, err
}

// LikesForProfile lists the dramas one profile liked, newest first.
func (s *Store) LikesForProfile(profileID int64) ([]string, error) {
	rows, err := s.reader().Query(`SELECT drama_id FROM drama_likes WHERE profile_id=? ORDER BY created_at DESC`, profileID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// PlaylistsForProfile lists one profile's lists with their item counts.
func (s *Store) PlaylistsForProfile(profileID int64) ([]Playlist, error) {
	rows, err := s.reader().Query(`SELECT p.id,p.name,p.created_at,p.updated_at,COUNT(i.drama_id)
		FROM playlists p LEFT JOIN playlist_items i ON i.playlist_id=p.id
		WHERE p.profile_id=? GROUP BY p.id ORDER BY p.updated_at DESC, p.id DESC`, profileID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Playlist{}
	for rows.Next() {
		var p Playlist
		if err := rows.Scan(&p.ID, &p.Name, &p.CreatedAt, &p.UpdatedAt, &p.Count); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// MaxPlaylistsLimit returns the admin-configured per-profile custom list cap.
func (s *Store) MaxPlaylistsLimit() int {
	limit := maxPlaylistsPerProfile
	if settings, err := s.AdminSettings(); err == nil {
		if n, err := strconv.Atoi(strings.TrimSpace(settings[customListsLimitKey])); err == nil && n >= 1 && n <= 100 {
			limit = n
		}
	}
	return limit
}

// CreatePlaylist adds one named list, refusing past the per-profile cap.
func (s *Store) CreatePlaylist(profileID int64, name string) (Playlist, bool, error) {
	var n int
	if err := s.reader().QueryRow(`SELECT COUNT(*) FROM playlists WHERE profile_id=?`, profileID).Scan(&n); err != nil {
		return Playlist{}, false, err
	}
	if n >= s.MaxPlaylistsLimit() {
		return Playlist{}, false, nil
	}
	now := time.Now().Unix()
	res, err := s.db.Exec(`INSERT INTO playlists(profile_id,name,created_at,updated_at) VALUES(?,?,?,?)`, profileID, name, now, now)
	if err != nil {
		return Playlist{}, false, err
	}
	id, _ := res.LastInsertId()
	return Playlist{ID: id, Name: name, CreatedAt: now, UpdatedAt: now}, true, nil
}

// RenamePlaylist renames one list the profile owns.
func (s *Store) RenamePlaylist(profileID, id int64, name string) (bool, error) {
	res, err := s.db.Exec(`UPDATE playlists SET name=?, updated_at=? WHERE id=? AND profile_id=?`, name, time.Now().Unix(), id, profileID)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// DeletePlaylist removes one list and its items, only if the profile owns it.
func (s *Store) DeletePlaylist(profileID, id int64) (bool, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	res, err := tx.Exec(`DELETE FROM playlists WHERE id=? AND profile_id=?`, id, profileID)
	if err != nil {
		return false, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return false, nil
	}
	if _, err := tx.Exec(`DELETE FROM playlist_items WHERE playlist_id=?`, id); err != nil {
		return false, err
	}
	return true, tx.Commit()
}

// ownsPlaylist reports whether the profile owns the list.
func (s *Store) ownsPlaylist(profileID, id int64) (bool, error) {
	var n int
	err := s.reader().QueryRow(`SELECT COUNT(*) FROM playlists WHERE id=? AND profile_id=?`, id, profileID).Scan(&n)
	return n > 0, err
}

// AddPlaylistItem adds a drama to one owned list; added is false when it was already there.
func (s *Store) AddPlaylistItem(profileID, id int64, dramaID string) (added bool, ok bool, err error) {
	ok, err = s.ownsPlaylist(profileID, id)
	if err != nil || !ok {
		return false, ok, err
	}
	res, err := s.db.Exec(`INSERT OR IGNORE INTO playlist_items(playlist_id,drama_id,added_at) VALUES(?,?,?)`, id, dramaID, time.Now().Unix())
	if err != nil {
		return false, true, err
	}
	n, _ := res.RowsAffected()
	if n > 0 {
		_, _ = s.db.Exec(`UPDATE playlists SET updated_at=? WHERE id=?`, time.Now().Unix(), id)
	}
	return n > 0, true, nil
}

// RemovePlaylistItem drops a drama from one owned list.
func (s *Store) RemovePlaylistItem(profileID, id int64, dramaID string) (bool, error) {
	ok, err := s.ownsPlaylist(profileID, id)
	if err != nil || !ok {
		return false, err
	}
	res, err := s.db.Exec(`DELETE FROM playlist_items WHERE playlist_id=? AND drama_id=?`, id, dramaID)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// PlaylistItems lists a list's drama ids, newest first; ok is false if not owned.
func (s *Store) PlaylistItems(profileID, id int64) ([]string, Playlist, bool, error) {
	var p Playlist
	if err := s.reader().QueryRow(`SELECT id,name,created_at,updated_at FROM playlists WHERE id=? AND profile_id=?`, id, profileID).
		Scan(&p.ID, &p.Name, &p.CreatedAt, &p.UpdatedAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, Playlist{}, false, nil
		}
		return nil, Playlist{}, false, err
	}
	rows, err := s.reader().Query(`SELECT drama_id FROM playlist_items WHERE playlist_id=? ORDER BY added_at DESC`, id)
	if err != nil {
		return nil, Playlist{}, true, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var d string
		if err := rows.Scan(&d); err != nil {
			return nil, Playlist{}, true, err
		}
		out = append(out, d)
	}
	return out, p, true, rows.Err()
}

// HistoryEntry is one drama in the watch history: its most recent episode, how far it
// got, and how many episodes of it were watched.
type HistoryEntry struct {
	SeriesID   string `json:"series_id"`
	VideoID    string `json:"video_id"`
	Caption    string `json:"caption"`
	DramaID    string `json:"drama_id,omitempty"`
	Title      string `json:"title,omitempty"`
	Cover      string `json:"cover"`
	Episode    int    `json:"episode"`
	PositionMs int64  `json:"position_ms"`
	DurationMs int64  `json:"duration_ms"`
	WatchedAt  int64  `json:"watched_at"`
	Episodes   int    `json:"episodes"`
	Finished   bool   `json:"finished"`
}

// HistoryForProfile groups saved positions by drama, most recently watched first. Rows
// without a series id are grouped by video id so nothing is lost.
func (s *Store) HistoryForProfile(profileID int64, limit int) ([]HistoryEntry, error) {
	if limit <= 0 || limit > 200 {
		limit = 200
	}
	rows, err := s.reader().Query(`SELECT video_id,series_id,cover,caption,part,position_ms,duration_ms,updated_at
		FROM progress WHERE profile_id=? ORDER BY updated_at DESC, rowid DESC`, profileID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	seen := map[string]int{}
	out := []HistoryEntry{}
	for rows.Next() {
		var e HistoryEntry
		var series string
		if err := rows.Scan(&e.VideoID, &series, &e.Cover, &e.Caption, &e.Episode, &e.PositionMs, &e.DurationMs, &e.WatchedAt); err != nil {
			return nil, err
		}
		e.SeriesID = series
		group := series
		if group == "" {
			group = e.VideoID
		}
		if i, ok := seen[group]; ok {
			out[i].Episodes++
			continue
		}
		if len(out) >= limit {
			continue
		}
		if did := strings.TrimPrefix(series, "drama:"); did != series && did != "" {
			e.DramaID = did
		}
		e.Finished = e.DurationMs > 0 && e.PositionMs >= e.DurationMs*9/10
		e.Episodes = 1
		seen[group] = len(out)
		out = append(out, e)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range out {
		if out[i].DramaID != "" {
			if row, ok, err := s.CatalogGet(out[i].DramaID); err == nil && ok {
				if row.TitleEn != "" {
					out[i].Title = row.TitleEn
				} else if row.Drama.Title != "" {
					out[i].Title = row.Drama.Title
				}
				if out[i].Cover == "" && row.Drama.Cover != "" {
					out[i].Cover = row.Drama.Cover
				}
			}
		}
		if out[i].Title == "" {
			out[i].Title = out[i].Caption
		}
	}
	return out, nil
}

// RenameProfile changes the name of one of the user's own profiles and returns it.
func (s *Store) RenameProfile(userID, id int64, name string) (Profile, bool, error) {
	res, err := s.db.Exec(`UPDATE profiles SET name=? WHERE id=? AND user_id=?`, name, id, userID)
	if err != nil {
		return Profile{}, false, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return Profile{}, false, nil
	}
	p, ok, err := s.ProfileForUser(userID, id)
	return p, ok, err
}

// The handlers below are the API the player and hub call; every one of them is a no-op
// for a signed-out visitor and reads or writes only the active profile.

func socialProfile(w http.ResponseWriter, r *http.Request, s *Server) (int64, bool) {
	profile, ok := s.viewer(r).DataProfile()
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "sign in first"})
		return 0, false
	}
	return profile, true
}

func dramaIDArg(raw string) (string, bool) {
	return CanonicalVideoID(raw)
}

func (s *Server) handlePostLike(w http.ResponseWriter, r *http.Request) {
	profile, ok := socialProfile(w, r, s)
	if !ok {
		return
	}
	var body struct {
		DramaID string `json:"drama_id"`
	}
	if json.NewDecoder(io.LimitReader(r.Body, 2048)).Decode(&body) != nil {
		writeJSONError(w, ErrBadInput)
		return
	}
	id, ok := dramaIDArg(body.DramaID)
	if !ok {
		writeJSONError(w, ErrBadInput)
		return
	}
	liked, count, err := s.st.LikeToggle(profile, id)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not update the like"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"liked": liked, "likes": count, "drama_id": id})
}

func (s *Server) handleGetLikes(w http.ResponseWriter, r *http.Request) {
	profile, ok := socialProfile(w, r, s)
	if !ok {
		return
	}
	items, err := s.st.LikesForProfile(profile)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "likes unavailable"})
		return
	}
	// items keeps the original id-only shape; dramas adds what a Likes tab
	// needs to render (title, cover, href) from the local catalog, no upstream.
	rows, err := s.st.CatalogByIDs(items)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "likes unavailable"})
		return
	}
	dramas := make([]HomeDrama, 0, len(items))
	for _, id := range items {
		row, ok := rows[id]
		if !ok {
			continue
		}
		d := homeDramaFromRow(row, row.Rank)
		if d.Cover == "" {
			d.Cover = LocalCoverRoute(id)
		}
		dramas = append(dramas, d)
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "dramas": dramas})
}

func (s *Server) handleGetLists(w http.ResponseWriter, r *http.Request) {
	profile, ok := socialProfile(w, r, s)
	if !ok {
		return
	}
	lists, err := s.st.PlaylistsForProfile(profile)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "lists unavailable"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"lists": lists, "max": s.st.MaxPlaylistsLimit()})
}

func (s *Server) handlePostList(w http.ResponseWriter, r *http.Request) {
	profile, ok := socialProfile(w, r, s)
	if !ok {
		return
	}
	var body struct {
		Name string `json:"name"`
	}
	if json.NewDecoder(io.LimitReader(r.Body, 2048)).Decode(&body) != nil {
		writeJSONError(w, ErrBadInput)
		return
	}
	name := CleanText(body.Name, maxPlaylistName)
	if name == "" {
		writeJSONError(w, ErrBadInput)
		return
	}
	list, ok, err := s.st.CreatePlaylist(profile, name)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not create the list"})
		return
	}
	if !ok {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "list limit reached"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"list": list})
}

func (s *Server) handlePostListUpdate(w http.ResponseWriter, r *http.Request) {
	profile, ok := socialProfile(w, r, s)
	if !ok {
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeJSONError(w, ErrBadInput)
		return
	}
	var body struct {
		Name string `json:"name"`
	}
	if json.NewDecoder(io.LimitReader(r.Body, 2048)).Decode(&body) != nil {
		writeJSONError(w, ErrBadInput)
		return
	}
	name := CleanText(body.Name, maxPlaylistName)
	if name == "" {
		writeJSONError(w, ErrBadInput)
		return
	}
	ok, err = s.st.RenamePlaylist(profile, id, name)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not rename the list"})
		return
	}
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "list not found"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "id": id, "name": name})
}

func (s *Server) handleDeleteList(w http.ResponseWriter, r *http.Request) {
	profile, ok := socialProfile(w, r, s)
	if !ok {
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeJSONError(w, ErrBadInput)
		return
	}
	ok, err = s.st.DeletePlaylist(profile, id)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not delete the list"})
		return
	}
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "list not found"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"deleted": true})
}

func (s *Server) handleGetListItems(w http.ResponseWriter, r *http.Request) {
	profile, ok := socialProfile(w, r, s)
	if !ok {
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeJSONError(w, ErrBadInput)
		return
	}
	items, list, ok, err := s.st.PlaylistItems(profile, id)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "list unavailable"})
		return
	}
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "list not found"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"list": list, "items": items})
}

func (s *Server) handlePostListItem(w http.ResponseWriter, r *http.Request) {
	profile, ok := socialProfile(w, r, s)
	if !ok {
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeJSONError(w, ErrBadInput)
		return
	}
	var body struct {
		DramaID string `json:"drama_id"`
	}
	if json.NewDecoder(io.LimitReader(r.Body, 2048)).Decode(&body) != nil {
		writeJSONError(w, ErrBadInput)
		return
	}
	dramaID, ok := dramaIDArg(body.DramaID)
	if !ok {
		writeJSONError(w, ErrBadInput)
		return
	}
	added, owned, err := s.st.AddPlaylistItem(profile, id, dramaID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not add to the list"})
		return
	}
	if !owned {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "list not found"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"added": added, "drama_id": dramaID})
}

func (s *Server) handleDeleteListItem(w http.ResponseWriter, r *http.Request) {
	profile, ok := socialProfile(w, r, s)
	if !ok {
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeJSONError(w, ErrBadInput)
		return
	}
	dramaID, ok := dramaIDArg(r.PathValue("drama"))
	if !ok {
		writeJSONError(w, ErrBadInput)
		return
	}
	removed, err := s.st.RemovePlaylistItem(profile, id, dramaID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not remove from the list"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"removed": removed})
}

func (s *Server) handleGetHistory(w http.ResponseWriter, r *http.Request) {
	profile, ok := socialProfile(w, r, s)
	if !ok {
		return
	}
	items, err := s.st.HistoryForProfile(profile, 100)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "history unavailable"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}
