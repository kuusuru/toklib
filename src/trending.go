package main

import (
	"log"
	"net/http"
	"sort"
	"time"
)

// playWindow is how long one recorded play keeps counting: the trending rail ranks the
// last seven days of real plays.
const playWindow = 7 * 24 * time.Hour

// playDedupe is how long the same episode counts once. A page reload or a browser retry
// is not a second play.
const playDedupe = 30 * time.Minute

// playRetention keeps the aggregate play log small: plays older than this cannot reach the
// seven-day ranking and are pruned on the next accepted play.
const playRetention = 90 * 24 * time.Hour

// RecordPlay logs one real play of an episode for the trending ranking. The same episode
// counts once per playDedupe window. No profile or viewer identity is stored, only the
// drama and episode ids.
func (s *Store) RecordPlay(dramaID, videoID string, at time.Time) error {
	if dramaID == "" || videoID == "" {
		return nil
	}
	ts := at.Unix()
	res, err := s.db.Exec(`INSERT INTO play_events(drama_id,video_id,played_at)
		SELECT ?,?,? WHERE NOT EXISTS (SELECT 1 FROM play_events WHERE video_id=? AND played_at>=?)`,
		dramaID, videoID, ts, videoID, ts-int64(playDedupe/time.Second))
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n > 0 {
		// Housekeeping on the same write: plays older than the retention window are no
		// longer rankable and are dropped. The time index keeps this a range delete.
		_, _ = s.db.Exec(`DELETE FROM play_events WHERE played_at<?`, ts-int64(playRetention/time.Second))
	}
	return nil
}

// PlayCountsSince returns the number of recorded plays per drama since the given time.
func (s *Store) PlayCountsSince(since time.Time) (map[string]int, error) {
	rows, err := s.db.Query(`SELECT drama_id,COUNT(*) FROM play_events WHERE played_at>=? GROUP BY drama_id`, since.Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var id string
		var n int
		if err := rows.Scan(&id, &n); err != nil {
			return nil, err
		}
		out[id] = n
	}
	return out, rows.Err()
}

// rankTrending orders dramas for the trending rail: real plays in the last seven days
// first, then TikTok's own view count as the fallback. It never invents a number; a drama
// with no plays simply keeps its place by views.
func rankTrending(rows []CatalogRow, plays7d map[string]int, limit int) []CatalogRow {
	out := append([]CatalogRow(nil), rows...)
	sort.SliceStable(out, func(i, j int) bool {
		pi, pj := plays7d[out[i].ID], plays7d[out[j].ID]
		if pi != pj {
			return pi > pj
		}
		if out[i].Views != out[j].Views {
			return out[i].Views > out[j].Views
		}
		return out[i].ID < out[j].ID
	})
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out
}

// recordPlay counts a real watch-page open. Prefetch and standby requests (fetch() sends
// Sec-Fetch-Dest: empty) are not plays, and paid episodes never reach this point.
func (s *Server) recordPlay(r *http.Request, video Video) {
	if video.DramaID == "" || video.Paid {
		return
	}
	if r.Method == http.MethodHead || r.Header.Get("Sec-Fetch-Dest") == "empty" ||
		r.Header.Get("Sec-Purpose") != "" || r.Header.Get("Purpose") != "" {
		return
	}
	if err := s.st.RecordPlay(video.DramaID, video.ID, time.Now()); err != nil {
		log.Printf("play record: %v", err)
	}
}

// TrendingView is the /trending page: the ranked catalog list with its honest source label.
type TrendingView struct {
	Title    string
	Subtitle string
	Items    []DramaItemView
	Source   string
}

func (s *Server) handleTrendingPage(w http.ResponseWriter, r *http.Request) {
	v := TrendingView{Title: "Trending"}
	rows, err := s.st.CatalogSample(400)
	if err != nil {
		s.render(w, "trending", v, http.StatusInternalServerError)
		return
	}
	plays, _ := s.st.PlayCountsSince(time.Now().Add(-playWindow))
	ranked := rankTrending(rows, plays, 100)
	// The plays label is only honest when a ranked drama actually has plays.
	v.Source = "tiktok_views"
	if len(ranked) > 0 && plays[ranked[0].ID] > 0 {
		v.Source = "plays_7d"
	}
	v.Subtitle = TrendingLabel(v.Source)
	for i, row := range ranked {
		v.Items = append(v.Items, dramaItemView(row.Drama, i+1))
	}
	w.Header().Set("Cache-Control", "public, s-maxage=30, stale-while-revalidate=60")
	s.render(w, "trending", v, http.StatusOK)
}

// TrendingLabel is the honest subtitle for the rail: what the order actually means.
func TrendingLabel(source string) string {
	if source == "plays_7d" {
		return "Most played in the last 7 days"
	}
	return "Most watched on TikTok"
}
