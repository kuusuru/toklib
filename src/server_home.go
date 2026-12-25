package main

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strconv"
	"time"
)

type HomeView struct {
	Title  string
	Notice string
	Error  string
}

func (s *Server) handleDramaHome(w http.ResponseWriter, r *http.Request) {
	v := HomeView{Title: "Dramas"}
	// The shell only ever showed resp.Notice, so building the full HomeData
	// (400-row sample + per-row quality lookups) here was pure TTFB. Keep
	// the cold-seed side effect and the empty-catalog notice via cheap
	// counts only; the React island fetches /api/home for the payload.
	s.svc.EnsureCatalogSeed(r.Context())
	if counts, err := s.st.CatalogCounts(); err == nil && counts.Total == 0 {
		if s.svc.CatalogSyncing() {
			v.Notice = "Building the live drama catalog…"
		} else {
			v.Notice = "The drama catalog is still loading. Try again shortly."
		}
	}
	// The shell must never be stale after a deploy: the hub bundle it points at is
	// versioned per build, and a cached shell would keep loading the previous one.
	w.Header().Set("Cache-Control", "no-cache")
	s.render(w, "index", v, http.StatusOK)
}

// handleHomeJSON serves the hub data for the static React bundle. A cold signed-in catalog seed
// happens inside HomeData (synchronous, bounded); a full category walk runs in the background.
// The anonymous payload is cached 30s (Service.homeJSON, singleflight, invalidated by
// syncCatalog); For You is injected per request on top of the cached bytes.
func (s *Server) handleHomeJSON(w http.ResponseWriter, r *http.Request) {
	started := time.Now()
	body, err := s.svc.homeJSON(r.Context())
	if err != nil {
		writeJSONError(w, err)
		return
	}
	// For You is additive and per-profile: only a signed-in profile with
	// onboarding picks gets a shelf; anonymous and un-onboarded users get none.
	if pv := s.viewer(r); pv.SignedIn() && pv.ProfileID > 0 {
		if forYou := s.svc.ForYouForProfile(pv.ProfileID); len(forYou) > 0 {
			var resp HomeDataResp
			if jsonErr := json.Unmarshal(body, &resp); jsonErr == nil {
				resp.ForYou = forYou
				if encoded, encErr := json.Marshal(resp); encErr == nil {
					body = encoded
				}
			}
		}
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body)
	if time.Since(started) > 2*time.Second {
		log.Printf("home data: %d bytes in %s", len(body), time.Since(started).Round(time.Millisecond))
	}
	if s.svc.cfg != nil && s.svc.cfg.CatalogFullAsync && s.svc.up != nil && s.svc.up.LoginState() == loginActive && !s.svc.CatalogSyncing() {
		cov := s.svc.loadCatalogCoverage()
		if cov.FullSyncedAt == 0 || time.Now().Unix()-cov.FullSyncedAt > int64(catalogFullRefreshTTL/time.Second) {
			go func() {
				ctx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
				defer cancel()
				if err := s.svc.SyncCatalog(ctx, true); err != nil && !errors.Is(err, context.Canceled) {
					log.Printf("drama catalog background full: %v", err)
				}
			}()
		}
	}
}

// handleCatalogAPI exposes real catalog counts/coverage and the paginated catalog. Only cached
// SQLite rows are read; no TikTok worker call is made from these endpoints.
func (s *Server) handleCatalogAPI(w http.ResponseWriter, r *http.Request) {
	offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	sort := NormalizeCatalogSort(r.URL.Query().Get("sort"))
	genre := CleanText(r.URL.Query().Get("genre"), 60)
	episodes := NormalizeEpisodesFilter(r.URL.Query().Get("episodes"))
	rows, total, err := s.st.CatalogQuery(CatalogFilter{
		GenreSlug: genre,
		Sort:      sort,
		Episodes:  episodes,
		Offset:    offset,
		Limit:     limit,
	})
	if err != nil {
		log.Printf("catalog page: %v", err)
		writeJSONError(w, err)
		return
	}
	items := make([]HomeDrama, 0, len(rows))
	for _, row := range rows {
		items = append(items, homeDramaFromRow(row, row.Rank))
	}
	w.Header().Set("Cache-Control", "public, s-maxage=30, stale-while-revalidate=60")
	w.Header().Set("Cache-Tag", "toklib-catalog")
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":       true,
		"offset":   offset,
		"limit":    limit,
		"sort":     sort,
		"genre":    genre,
		"episodes": episodes,
		"total":    total,
		"items":    items,
		"catalog":  s.svc.catalogSummary(),
	})
}

// handleCatalogSearchAPI searches the SQLite catalog (title/description/theme JSON), paginated
// with TikTok's offset token when the live search is used for more pages.
func (s *Server) handleCatalogSearchAPI(w http.ResponseWriter, r *http.Request) {
	q := CleanText(r.URL.Query().Get("q"), 80)
	offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	genre := CleanText(r.URL.Query().Get("genre"), 60)
	episodes := NormalizeEpisodesFilter(r.URL.Query().Get("episodes"))
	sort := NormalizeSearchSort(r.URL.Query().Get("sort"))
	rows, total, err := s.st.CatalogSearchFiltered(q, genre, episodes, sort, offset, limit)
	if err != nil {
		log.Printf("catalog search: %v", err)
		writeJSONError(w, err)
		return
	}
	items := make([]HomeDrama, 0, len(rows))
	for _, row := range rows {
		items = append(items, homeDramaFromRow(row, row.Rank))
	}
	nextOffset := offset + len(items)
	w.Header().Set("Cache-Control", "public, s-maxage=30, stale-while-revalidate=60")
	w.Header().Set("Cache-Tag", "toklib-catalog")
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":          true,
		"q":           q,
		"genre":       genre,
		"episodes":    episodes,
		"sort":        sort,
		"items":       items,
		"total":       total,
		"offset":      offset,
		"next_offset": nextOffset,
		"has_more":    nextOffset < total,
		"catalog":     s.svc.catalogSummary(),
	})
}

// handleCatalogSyncAPI triggers one explicit quick/full catalog refresh for a signed-in session.
func (s *Server) handleCatalogSyncAPI(w http.ResponseWriter, r *http.Request) {
	if s.svc.up == nil || s.svc.up.LoginState() != loginActive {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": "The catalog collector session is not available.", "catalog": s.svc.catalogSummary()})
		return
	}
	full := r.URL.Query().Get("full") == "1"
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Minute)
	defer cancel()
	err := s.svc.SyncCatalog(ctx, full)
	if err == nil {
		mode := "quick"
		if full {
			mode = "full"
		}
		s.auditAdmin(r, "catalog.sync", "catalog", "", mode)
	}
	out := map[string]any{"ok": err == nil, "full": full, "catalog": s.svc.catalogSummary()}
	if err != nil {
		out["error"] = friendlyDramaError(err)
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, out)
}

func truncateQuery(s string) string {
	if len(s) > 40 {
		return s[:40]
	}
	return s
}
