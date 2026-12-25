package main

import (
	"log"
	"math"
	"net/http"
	"os"
	"sort"
	"strings"
)

// ProfileGenreStat is one genre derived from a profile's real watch history.
type ProfileGenreStat struct {
	Slug  string `json:"slug"`
	Name  string `json:"name"`
	Count int    `json:"count"`
}

// ProfileWatchStats holds live, database-backed stats for one profile.
type ProfileWatchStats struct {
	EpisodesWatched int     `json:"episodes_watched"`
	DramasFinished  int     `json:"dramas_finished"`
	HoursWatched    float64 `json:"hours_watched"`
	HoursLabel      string  `json:"hours_label"`
}

// ProfilePageView backs GET /profile.
type ProfilePageView struct {
	Title           string
	Profile         Profile
	ProfilesCount   int
	IsAdmin         bool
	Stats           ProfileWatchStats
	FavouriteGenres []ProfileGenreStat
	HasPrivacyPage  bool
	PublishableKey  string
	FrontendAPI     string
	ClerkScript     string
}

// ProfileEpisodesWatchedCount returns the number of distinct episodes with
// watch history recorded for profileID.
func (s *Store) ProfileEpisodesWatchedCount(profileID int64) (int, error) {
	if profileID <= 0 {
		return 0, nil
	}
	var count int
	err := s.reader().QueryRow(`SELECT COUNT(DISTINCT video_id) FROM progress WHERE profile_id=? AND video_id <> ''`, profileID).Scan(&count)
	return count, err
}

// ProfileStats computes live watch statistics and favourite genres for one
// profile purely from existing progress, drama_catalog, cache, and genre tables.
//
// Definitions:
//   - EpisodesWatched: distinct non-empty video_id rows in progress.
//   - HoursWatched: sum of watched position_ms (clamped to duration_ms when > 0),
//     divided by 3,600,000 and rounded to 1 decimal place.
//   - DramasFinished: distinct series_id where distinct finished episodes
//     (matching progressFinished) >= known total episodes (> 0).
//   - FavouriteGenres: canonical non-merged genres linked to the profile's
//     watched dramas, ranked by distinct episodes watched, then watch time.
func (s *Store) ProfileStats(profileID int64) (ProfileWatchStats, []ProfileGenreStat, error) {
	stats := ProfileWatchStats{HoursLabel: "0"}
	favs := []ProfileGenreStat{}
	if profileID <= 0 {
		return stats, favs, nil
	}

	rows, err := s.reader().Query(
		`SELECT video_id, series_id, position_ms, duration_ms FROM progress WHERE profile_id=? AND video_id <> ''`,
		profileID,
	)
	if err != nil {
		return stats, favs, err
	}
	defer rows.Close()

	seenVideos := map[string]bool{}
	seriesNeeded := map[string]bool{}
	seriesFinished := map[string]map[string]bool{}
	seriesVideos := map[string]map[string]bool{}
	seriesWatchMs := map[string]int64{}
	var totalMs int64

	for rows.Next() {
		var p Progress
		if err := rows.Scan(&p.VideoID, &p.SeriesID, &p.PositionMs, &p.DurationMs); err != nil {
			return stats, favs, err
		}
		seenVideos[p.VideoID] = true
		ms := p.PositionMs
		if ms < 0 {
			ms = 0
		}
		if p.DurationMs > 0 && ms > p.DurationMs {
			ms = p.DurationMs
		}
		totalMs += ms
		if p.SeriesID != "" {
			seriesNeeded[p.SeriesID] = true
			if seriesVideos[p.SeriesID] == nil {
				seriesVideos[p.SeriesID] = map[string]bool{}
			}
			seriesVideos[p.SeriesID][p.VideoID] = true
			seriesWatchMs[p.SeriesID] += ms
			if progressFinished(p) {
				if seriesFinished[p.SeriesID] == nil {
					seriesFinished[p.SeriesID] = map[string]bool{}
				}
				seriesFinished[p.SeriesID][p.VideoID] = true
			}
		}
	}
	if err := rows.Err(); err != nil {
		return stats, favs, err
	}

	stats.EpisodesWatched = len(seenVideos)
	hours := math.Round((float64(totalMs)/3_600_000.0)*10) / 10
	stats.HoursWatched = hours
	stats.HoursLabel = trimDecimal(hours)

	if len(seriesNeeded) == 0 {
		return stats, favs, nil
	}

	// Map opaque series_id (s_<sha1>) back to drama_catalog.id and total episode counts.
	type seriesMeta struct {
		dramaID   string
		totalEps  int
	}
	sidMeta := map[string]seriesMeta{}
	catRows, err := s.reader().Query(`SELECT id, episodes FROM drama_catalog`)
	if err == nil {
		for catRows.Next() {
			var did string
			var eps int
			if scanErr := catRows.Scan(&did, &eps); scanErr != nil {
				continue
			}
			sid := dramaSeriesID(did)
			if seriesNeeded[sid] {
				sidMeta[sid] = seriesMeta{dramaID: did, totalEps: eps}
			}
		}
		catRows.Close()
	}

	for sid := range seriesNeeded {
		meta := sidMeta[sid]
		if meta.totalEps <= 0 {
			var cached DramaSeries
			if _, _, found, cerr := s.CacheGet("series:"+sid, &cached); cerr == nil && found && len(cached.Parts) > 0 {
				meta.totalEps = len(cached.Parts)
				sidMeta[sid] = meta
			}
		}
		if meta.totalEps > 0 && len(seriesFinished[sid]) >= meta.totalEps {
			stats.DramasFinished++
		}
	}

	// Aggregate favourite genres from matched watched dramas.
	dramaToSeries := map[string][]string{}
	dramaIDs := make([]string, 0, len(sidMeta))
	for sid, meta := range sidMeta {
		if meta.dramaID == "" {
			continue
		}
		if _, exists := dramaToSeries[meta.dramaID]; !exists {
			dramaIDs = append(dramaIDs, meta.dramaID)
		}
		dramaToSeries[meta.dramaID] = append(dramaToSeries[meta.dramaID], sid)
	}
	if len(dramaIDs) == 0 {
		return stats, favs, nil
	}

	placeholders := make([]string, len(dramaIDs))
	args := make([]any, len(dramaIDs))
	for i, did := range dramaIDs {
		placeholders[i] = "?"
		args[i] = did
	}
	gRows, err := s.reader().Query(
		`SELECT dg.drama_id, g.slug, g.name
		 FROM drama_genres dg
		 JOIN genres g ON g.id = dg.genre_id
		 WHERE g.merged_into = 0 AND dg.drama_id IN (`+strings.Join(placeholders, ",")+`)`,
		args...,
	)
	if err != nil {
		return stats, favs, err
	}
	defer gRows.Close()

	type genreAgg struct {
		slug    string
		name    string
		videos  map[string]bool
		watchMs int64
	}
	aggs := map[string]*genreAgg{}
	for gRows.Next() {
		var did, slug, name string
		if err := gRows.Scan(&did, &slug, &name); err != nil {
			continue
		}
		a := aggs[slug]
		if a == nil {
			a = &genreAgg{slug: slug, name: name, videos: map[string]bool{}}
			aggs[slug] = a
		}
		for _, sid := range dramaToSeries[did] {
			a.watchMs += seriesWatchMs[sid]
			for vid := range seriesVideos[sid] {
				a.videos[vid] = true
			}
		}
	}
	if err := gRows.Err(); err != nil {
		return stats, favs, err
	}

	list := make([]*genreAgg, 0, len(aggs))
	for _, a := range aggs {
		if len(a.videos) > 0 {
			list = append(list, a)
		}
	}
	sort.Slice(list, func(i, j int) bool {
		if len(list[i].videos) != len(list[j].videos) {
			return len(list[i].videos) > len(list[j].videos)
		}
		if list[i].watchMs != list[j].watchMs {
			return list[i].watchMs > list[j].watchMs
		}
		return list[i].name < list[j].name
	})
	if len(list) > 8 {
		list = list[:8]
	}
	for _, a := range list {
		favs = append(favs, ProfileGenreStat{Slug: a.slug, Name: a.name, Count: len(a.videos)})
	}
	return stats, favs, nil
}

func (s *Server) hasPrivacyPage() bool {
	p, ok, err := s.st.SitePageBySlug("privacy")
	return err == nil && ok && p.Public()
}

func (s *Server) handleProfilePage(w http.ResponseWriter, r *http.Request) {
	pv := s.viewer(r)
	if !pv.SignedIn() {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Cloudflare-CDN-Cache-Control", "no-store")
		http.Redirect(w, r, "/signin", http.StatusFound)
		return
	}
	p, ok, err := s.st.ProfileForUser(pv.UserID, pv.ProfileID)
	if err != nil {
		log.Printf("profile load: %v", err)
		http.Error(w, "could not load profile", http.StatusInternalServerError)
		return
	}
	if !ok {
		http.Redirect(w, r, "/profiles", http.StatusFound)
		return
	}
	profs, _ := s.st.ProfilesForUser(pv.UserID)
	stats, favs, err := s.st.ProfileStats(pv.ProfileID)
	if err != nil {
		log.Printf("profile stats %d: %v", pv.ProfileID, err)
	}
	v := ProfilePageView{
		Title:           "Profile",
		Profile:         p,
		ProfilesCount:   len(profs),
		IsAdmin:         pv.Role == "admin",
		Stats:           stats,
		FavouriteGenres: favs,
		HasPrivacyPage:  s.hasPrivacyPage(),
	}
	if clerkConfigured() {
		v.PublishableKey = strings.TrimSpace(os.Getenv("CLERK_PUBLISHABLE_KEY"))
		v.FrontendAPI = clerkFrontendAPI()
		v.ClerkScript = clerkScriptURL()
	}
	s.render(w, "profile", v, http.StatusOK)
}

func (s *Server) handleAPIProfileStats(w http.ResponseWriter, r *http.Request) {
	pv := s.viewer(r)
	if !pv.SignedIn() {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "sign in first"})
		return
	}
	p, ok, err := s.st.ProfileForUser(pv.UserID, pv.ProfileID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "profile unavailable"})
		return
	}
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "profile not found"})
		return
	}
	stats, favs, err := s.st.ProfileStats(pv.ProfileID)
	if err != nil {
		log.Printf("api profile stats %d: %v", pv.ProfileID, err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "stats unavailable"})
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":               true,
		"profile":          profileJSON(p),
		"stats":            stats,
		"favourite_genres": favs,
		"has_privacy_page": s.hasPrivacyPage(),
	})
}
