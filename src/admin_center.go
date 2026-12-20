package main

import (
	"log"
	"net/http"
	"os"
	"time"
)

// AdminCenterData backs the /admin dashboard panels. Every value is real data
// from the store, the service or the filesystem; secrets never appear.
type AdminCenterData struct {
	Settings          map[string]string
	Flash             string
	ClerkConfigured   bool
	AdminGateMode     string
	UserCount         int
	ProfileCount      int
	SessionCount      int
	PublicOrigin      string
	GenreCount        int
	GenreLinks        int
	Plays7d           int
	TrendingSource    string
	ReviewPending     int
	ReviewApproved    int
	ReviewRejected    int
	CacheEnabled      bool
	CacheHits         int64
	CacheMisses       int64
	CacheUsedBytes    int64
	CacheCapacity     int64
	CacheFillFailures int64
	ColdEnabled       bool
	ColdHits          int64
	ColdMisses        int64
	ColdBytes         int64
	UploadsFailed     int64
	PromotesFailed    int64
	UploadQueue       int
	PromoteQueue      int
	DBBytes           int64
	WorkerEnabled     bool
	WorkerState       string
	WorkerPasswordSet bool
	TranslatorPaused  string
	// Genres backs the seasonal-shelf genre picker; the shelf's own keys live in
	// Settings like every other allow-listed setting.
	Genres []Genre
}

func (s *Server) handleAdminSettingsSave(w http.ResponseWriter, r *http.Request) {
	key, value := r.FormValue("key"), r.FormValue("value")
	if err := s.st.SetAdminSetting(key, value); err != nil {
		log.Printf("admin setting %s: %v", key, err)
		http.Redirect(w, r, "/admin?error=setting", http.StatusSeeOther)
		return
	}
	// /api/home is cached for 30s; a setting change must show on the next load.
	if s.svc != nil {
		s.svc.invalidateHomeCache()
	}
	http.Redirect(w, r, "/admin?saved=setting", http.StatusSeeOther)
}

func (s *Server) adminCenterData(r *http.Request) AdminCenterData {
	d := AdminCenterData{TrendingSource: "7-day play counts, then TikTok view count", TranslatorPaused: "0"}
	if settings, err := s.st.AdminSettings(); err == nil {
		d.Settings = settings
		d.TranslatorPaused = settings["translator_paused"]
	}
	switch r.URL.Query().Get("saved") {
	case "setting":
		d.Flash = "Setting saved."
	}
	switch r.URL.Query().Get("error") {
	case "setting":
		d.Flash = "That setting was not saved."
	}
	d.ClerkConfigured = clerkConfigured()
	d.PublicOrigin = os.Getenv("TOKLIB_PUBLIC_ORIGIN")
	d.AdminGateMode = "loopback"
	if os.Getenv("TOKLIB_ADMIN_TOKEN") != "" {
		d.AdminGateMode = "token"
	} else if len(os.Getenv("TOKLIB_ADMIN_USER_IDS")) > 0 {
		d.AdminGateMode = "Clerk admin"
	}
	if users, err := s.st.AdminUsers(); err == nil {
		d.UserCount = len(users)
	}
	if n, err := s.st.CountProfiles(); err == nil {
		d.ProfileCount = n
	}
	if n, err := s.st.CountSessions(); err == nil {
		d.SessionCount = n
	}
	if g, links, err := s.st.GenreCounts(); err == nil {
		d.GenreCount, d.GenreLinks = g, links
	}
	if genres, err := s.st.GenreList(); err == nil {
		d.Genres = genres
	}
	if plays, err := s.st.PlayCountsSince(time.Now().AddDate(0, 0, -7)); err == nil {
		for _, n := range plays {
			d.Plays7d += n
		}
	}
	if pending, approved, rejected, err := s.st.ReviewCountsByStatus(); err == nil {
		d.ReviewPending, d.ReviewApproved, d.ReviewRejected = pending, approved, rejected
	}
	if s.svc != nil && s.svc.mediaCache != nil {
		if stats := s.svc.mediaCache.Stats(); stats["enabled"] == true {
			d.CacheEnabled = true
			d.CacheHits, _ = stats["hits"].(int64)
			d.CacheMisses, _ = stats["misses"].(int64)
			d.CacheUsedBytes, _ = stats["used_bytes"].(int64)
			d.CacheCapacity, _ = stats["capacity_bytes"].(int64)
			d.CacheFillFailures, _ = stats["fill_failures"].(int64)
			d.ColdEnabled, _ = stats["cold_enabled"].(bool)
			d.ColdHits, _ = stats["cold_hits"].(int64)
			d.ColdMisses, _ = stats["cold_misses"].(int64)
			d.ColdBytes, _ = stats["cold_bytes"].(int64)
			d.UploadsFailed, _ = stats["uploads_failed"].(int64)
			d.PromotesFailed, _ = stats["promotes_failed"].(int64)
			d.UploadQueue, _ = stats["upload_queue"].(int)
			d.PromoteQueue, _ = stats["promote_queue"].(int)
		}
	}
	if s.svc != nil && s.svc.cfg != nil {
		if info, err := os.Stat(s.svc.cfg.DBPath()); err == nil {
			d.DBBytes = info.Size()
		}
	}
	if s.svc != nil && s.svc.up != nil {
		d.WorkerEnabled = s.svc.up.LoginEnabled()
		d.WorkerState = loginStateLabel(s.svc.up.LoginState())
		d.WorkerPasswordSet = s.svc.up.PasswordLoginSaved()
	}
	return d
}
