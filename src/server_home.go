package main

import (
	"context"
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
	resp := s.svc.HomeData(r.Context())
	v.Notice = resp.Notice
	// The shell must never be stale after a deploy: the hub bundle it points at is
	// versioned per build, and a cached shell would keep loading the previous one.
	w.Header().Set("Cache-Control", "no-cache")
	s.render(w, "index", v, http.StatusOK)
}

// handleHomeJSON serves the hub data for the static React bundle. A cold signed-in catalog seed
// happens inside HomeData (synchronous, bounded); a full category walk runs in the background.
func (s *Server) handleHomeJSON(w http.ResponseWriter, r *http.Request) {
	started := time.Now()
	resp := s.svc.HomeData(r.Context())
	// For You is additive and per-profile: only a signed-in profile with
	// onboarding picks gets a shelf; anonymous and un-onboarded users get none.
	if pv := s.viewer(r); pv.SignedIn() && pv.ProfileID > 0 {
		resp.ForYou = s.svc.ForYouForProfile(pv.ProfileID)
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, resp)
	if time.Since(started) > 2*time.Second {
		log.Printf("home data: %d items in %s", resp.Catalog.Total, time.Since(started).Round(time.Millisecond))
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
	rows, err := s.st.CatalogPage(offset, limit)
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
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "offset": offset, "limit": limit, "items": items, "catalog": s.svc.catalogSummary()})
}

// handleCatalogSearchAPI searches the SQLite catalog (title/description/theme JSON), paginated
// with TikTok's offset token when the live search is used for more pages.
func (s *Server) handleCatalogSearchAPI(w http.ResponseWriter, r *http.Request) {
	q := CleanText(r.URL.Query().Get("q"), 80)
	offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	rows, total, err := s.st.CatalogSearch(q, offset, limit)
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
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "q": q, "items": items, "total": total, "offset": offset, "next_offset": nextOffset, "has_more": nextOffset < total, "catalog": s.svc.catalogSummary()})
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
