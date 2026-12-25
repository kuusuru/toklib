package main

import (
	"encoding/json"
	"io"
	"net/http"
)

// Onboarding: new registrations pick genres from the existing genre list; the
// picks are stored per profile and drive the personalized For You shelf.

// SetProfileGenres replaces a profile's genre picks. Unknown or merged genre
// ids are dropped, so only genres from the existing taxonomy are stored.
func (s *Store) SetProfileGenres(profileID int64, genreIDs []int64) error {
	if _, err := s.db.Exec(`DELETE FROM profile_genres WHERE profile_id=?`, profileID); err != nil {
		return err
	}
	if len(genreIDs) == 0 {
		return nil
	}
	valid, err := s.db.Query(`SELECT id FROM genres WHERE merged_into=0`)
	if err != nil {
		return err
	}
	allowed := map[int64]bool{}
	for valid.Next() {
		var id int64
		if err := valid.Scan(&id); err != nil {
			valid.Close()
			return err
		}
		allowed[id] = true
	}
	valid.Close()
	seen := map[int64]bool{}
	for _, id := range genreIDs {
		if !allowed[id] || seen[id] {
			continue
		}
		seen[id] = true
		if _, err := s.db.Exec(`INSERT INTO profile_genres(profile_id, genre_id) VALUES(?,?)`, profileID, id); err != nil {
			return err
		}
	}
	return nil
}

// ProfileGenres returns a profile's stored genre picks.
func (s *Store) ProfileGenres(profileID int64) ([]int64, error) {
	rows, err := s.reader().Query(`SELECT genre_id FROM profile_genres WHERE profile_id=? ORDER BY genre_id`, profileID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []int64{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// onboardingGenre is the onboarding API item: the unchanged Genre fields plus
// the same-origin card artwork picked for it.
type onboardingGenre struct {
	Genre
	Image string `json:"image"`
}

// onboardingCoveredIDs lists every published catalog drama that has poster art.
// Cached poster media (key d:<id>) is preferred first, then views DESC, id ASC
// so every choice is deterministic and most chosen images are instant.
func (s *Store) onboardingCoveredIDs() ([]string, error) {
	rows, err := s.reader().Query(`SELECT c.id FROM drama_catalog c
		WHERE c.hq_status='published' AND TRIM(COALESCE(json_extract(c.data,'$.cover'),'')) <> ''
		ORDER BY CASE WHEN EXISTS(SELECT 1 FROM media m WHERE m.key='d:'||c.id) THEN 0 ELSE 1 END,
			c.views DESC, c.id ASC`)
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
		if id != "" {
			out = append(out, id)
		}
	}
	return out, rows.Err()
}

// onboardingGenreDramaIDs maps each genre to its covered dramas in the same
// deterministic cached-first, then views DESC, id ASC order.
func (s *Store) onboardingGenreDramaIDs() (map[int64][]string, error) {
	rows, err := s.reader().Query(`SELECT dg.genre_id, c.id
		FROM drama_genres dg JOIN drama_catalog c ON c.id=dg.drama_id
		WHERE c.hq_status='published' AND TRIM(COALESCE(json_extract(c.data,'$.cover'),'')) <> ''
		ORDER BY dg.genre_id ASC,
			CASE WHEN EXISTS(SELECT 1 FROM media m WHERE m.key='d:'||c.id) THEN 0 ELSE 1 END,
			c.views DESC, c.id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64][]string{}
	for rows.Next() {
		var gid int64
		var id string
		if err := rows.Scan(&gid, &id); err != nil {
			return nil, err
		}
		if id != "" {
			out[gid] = append(out[gid], id)
		}
	}
	return out, rows.Err()
}

// assignOnboardingGenreImages picks one poster per genre, preferring a unique
// covered drama within the genre, then any unused covered drama, then any
// covered drama. Callers pass candidate lists cached-first, then highest views.
// Genres are processed in GenreList order, so the first genres claim their best
// art. fallbackURL is used only when the catalog has no covered drama at all.
func assignOnboardingGenreImages(genres []Genre, covered []string, byGenre map[int64][]string, fallbackURL string) []onboardingGenre {
	used := make(map[string]bool, len(covered))
	out := make([]onboardingGenre, 0, len(genres))
	for _, g := range genres {
		picked := ""
		for _, id := range byGenre[g.ID] {
			if id != "" && !used[id] {
				picked = id
				break
			}
		}
		if picked == "" {
			for _, id := range covered {
				if id != "" && !used[id] {
					picked = id
					break
				}
			}
		}
		if picked == "" {
			for _, id := range covered {
				if id != "" {
					picked = id
					break
				}
			}
		}
		image := fallbackURL
		if picked != "" {
			used[picked] = true
			image = "/s/d/" + picked + "?w=720"
		}
		out = append(out, onboardingGenre{Genre: g, Image: image})
	}
	return out
}

// OnboardingGenres returns the genre list with one card artwork URL per genre.
func (s *Store) OnboardingGenres(fallbackURL string) ([]onboardingGenre, error) {
	genres, err := s.GenreList()
	if err != nil {
		return nil, err
	}
	covered, err := s.onboardingCoveredIDs()
	if err != nil {
		return nil, err
	}
	byGenre, err := s.onboardingGenreDramaIDs()
	if err != nil {
		return nil, err
	}
	return assignOnboardingGenreImages(genres, covered, byGenre, fallbackURL), nil
}

// ForYouCatalog returns top dramas in any of the given genres, views-first.
func (s *Store) ForYouCatalog(genreIDs []int64, limit int) ([]CatalogRow, error) {
	if len(genreIDs) == 0 || limit <= 0 {
		return nil, nil
	}
	if limit > 24 {
		limit = 24
	}
	q := `SELECT c.data,c.sources,c.rank,c.first_seen,c.release_at,c.last_seen,c.updated_at,c.title_en,c.description_en,c.source_lang,c.translated_hash,c.translated_at,c.translate_attempts,c.translate_next_at
		FROM drama_catalog c JOIN drama_genres dg ON dg.drama_id=c.id
		WHERE dg.genre_id IN (`
	for i := range genreIDs {
		if i > 0 {
			q += ","
		}
		q += "?"
	}
	q += `) GROUP BY c.id ORDER BY MAX(c.views) DESC, c.id ASC LIMIT ?`
	args := make([]any, 0, len(genreIDs)+1)
	for _, id := range genreIDs {
		args = append(args, id)
	}
	args = append(args, limit)
	return s.catalogRowsQuery(q, args...)
}

// ForYouForProfile builds the personalized shelf for a profile. Empty when the
// profile has no picks, so anonymous and un-onboarded users see no shelf.
func (s *Service) ForYouForProfile(profileID int64) []HomeDrama {
	if profileID <= 0 {
		return nil
	}
	ids, err := s.st.ProfileGenres(profileID)
	if err != nil || len(ids) == 0 {
		return nil
	}
	rows, err := s.st.ForYouCatalog(ids, 12)
	if err != nil || len(rows) == 0 {
		return nil
	}
	out := []HomeDrama{}
	for i, r := range rows {
		out = append(out, withQuality(homeDramaFromRow(r, i+1), s.qualityForCatalogRow(r)))
	}
	out = dedupeHomeDramas(out)
	return s.posterGated(out)
}

type OnboardingView struct {
	Title string
}

func (s *Server) handleOnboardingPage(w http.ResponseWriter, r *http.Request) {
	if pv := s.viewer(r); !pv.SignedIn() {
		http.Redirect(w, r, "/signin", http.StatusFound)
		return
	}
	s.render(w, "onboarding", OnboardingView{Title: "Pick your genres"}, http.StatusOK)
}

func (s *Server) handleAPIOnboardingGenres(w http.ResponseWriter, r *http.Request) {
	pv := s.viewer(r)
	if !pv.SignedIn() {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "sign in first"})
		return
	}
	if r.Method == http.MethodGet {
		genres, err := s.st.OnboardingGenres(assetURL("onboarding-fallback.jpg"))
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "genres unavailable"})
			return
		}
		picks := []int64{}
		if pv.ProfileID > 0 {
			if picks, err = s.st.ProfileGenres(pv.ProfileID); err != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "genres unavailable"})
				return
			}
		}
		writeJSON(w, http.StatusOK, map[string]any{"genres": genres, "picks": picks})
		return
	}
	var body struct {
		GenreIDs []int64 `json:"genre_ids"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 8192)).Decode(&body); err != nil {
		writeJSONError(w, ErrBadInput)
		return
	}
	if pv.ProfileID <= 0 {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "sign in first"})
		return
	}
	if err := s.st.SetProfileGenres(pv.ProfileID, body.GenreIDs); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not save picks"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
