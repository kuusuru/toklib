package main

import (
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// Featured / seasonal shelf keys. The shelf is admin-driven: once these exist, a
// seasonal swap is a settings change, never a deploy.
const (
	featuredShelfEnabledKey = "featured_shelf_enabled"
	featuredShelfGenreKey   = "featured_shelf_genre"
	featuredShelfLabelKey   = "featured_shelf_label"
	featuredShelfLabelMax   = 40
	featuredShelfItemsMax   = 12
	customListsLimitKey     = "custom_lists_limit"
	paywallEnabledKey       = "paywall_enabled"
	freeEpisodeLimitKey     = "free_episode_limit"
	episodeRangeSizeKey     = "episode_range_size"
)

// adminSettingSpec is the single allow-list for admin_settings: key, kind, default
// and (for integers) range. Nothing outside this list is ever stored or rendered.
type adminSettingSpec struct {
	key      string
	kind     string // "bool" (0/1), "int", "slug" or "text"
	def      string
	min, max int
}

var adminSettingSpecs = []adminSettingSpec{
	{key: "player_up_next_enabled", kind: "bool", def: "1"},
	{key: "player_up_next_seconds", kind: "int", def: "5", min: 3, max: 10},
	{key: "player_autoplay_default", kind: "bool", def: "1"},
	{key: "translator_paused", kind: "bool", def: "0"},
	{key: customListsLimitKey, kind: "int", def: "20", min: 1, max: 100},
	// Seasonal shelf: off by default. The genre must be an existing canonical slug,
	// and the label is short text (empty falls back to the genre name on render).
	{key: featuredShelfEnabledKey, kind: "bool", def: "0"},
	{key: featuredShelfGenreKey, kind: "slug", def: ""},
	{key: featuredShelfLabelKey, kind: "text", def: "", max: featuredShelfLabelMax},
	// Playback access: the entitlement check reads these. The paywall stays off
	// until the checkout phase ships, so nothing is locked by default.
	{key: paywallEnabledKey, kind: "bool", def: "0"},
	{key: freeEpisodeLimitKey, kind: "int", def: "5", min: 1, max: 50},
	// Episodes per range tab on the drama page and in the player sheet.
	{key: episodeRangeSizeKey, kind: "int", def: "24", min: 6, max: 48},
}

func adminSettingSpecFor(key string) (adminSettingSpec, bool) {
	for _, spec := range adminSettingSpecs {
		if spec.key == key {
			return spec, true
		}
	}
	return adminSettingSpec{}, false
}

// ValidateAdminSetting checks a key and value against the allow-list.
func ValidateAdminSetting(key, value string) error {
	spec, ok := adminSettingSpecFor(key)
	if !ok {
		return fmt.Errorf("unknown setting %q", key)
	}
	switch spec.kind {
	case "bool":
		if value != "0" && value != "1" {
			return fmt.Errorf("%s must be 0 or 1", key)
		}
	case "int":
		n, err := strconv.Atoi(strings.TrimSpace(value))
		if err != nil || n < spec.min || n > spec.max {
			return fmt.Errorf("%s must be %d..%d", key, spec.min, spec.max)
		}
	case "slug":
		// Empty means "no shelf". Anything else must look like a genre slug; the
		// store checks that the genre actually exists before saving.
		if value != "" && !validAdminSlug(value) {
			return fmt.Errorf("%s must be a genre slug", key)
		}
	case "text":
		if len([]rune(value)) > spec.max {
			return fmt.Errorf("%s must be at most %d characters", key, spec.max)
		}
		for _, r := range value {
			if unicode.IsControl(r) {
				return fmt.Errorf("%s contains an unsupported character", key)
			}
		}
	}
	return nil
}

// validAdminSlug mirrors the shape genreSlug produces: lowercase letters and
// digits, single hyphens between groups, nothing else.
func validAdminSlug(s string) bool {
	if s == "" || len(s) > 60 {
		return false
	}
	dash := false
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			dash = false
		case r == '-' && !dash:
			dash = true
		default:
			return false
		}
	}
	return !dash
}

// AdminSettings returns effective values: stored values over allow-list defaults.
func (s *Store) AdminSettings() (map[string]string, error) {
	out := make(map[string]string, len(adminSettingSpecs))
	for _, spec := range adminSettingSpecs {
		out[spec.key] = spec.def
	}
	rows, err := s.reader().Query(`SELECT key,value FROM admin_settings`)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return out, err
		}
		if _, ok := adminSettingSpecFor(k); ok {
			out[k] = v
		}
	}
	return out, rows.Err()
}

// SetAdminSetting validates then upserts one allow-listed setting.
func (s *Store) SetAdminSetting(key, value string) error {
	spec, ok := adminSettingSpecFor(key)
	if !ok {
		return fmt.Errorf("unknown setting %q", key)
	}
	if spec.kind == "text" || spec.kind == "slug" {
		value = strings.TrimSpace(value)
	}
	if err := ValidateAdminSetting(key, value); err != nil {
		return err
	}
	// A slug is only useful when it resolves: reject a typo instead of storing a
	// shelf that silently never renders.
	if spec.kind == "slug" && value != "" {
		if _, found, err := s.GenreBySlug(value); err != nil {
			return err
		} else if !found {
			return fmt.Errorf("unknown genre %q", value)
		}
	}
	if spec.kind == "int" {
		value = strconv.Itoa(mustAtoi(value))
	}
	_, err := s.db.Exec(`INSERT INTO admin_settings(key,value,updated_at) VALUES(?,?,?)
		ON CONFLICT(key) DO UPDATE SET value=excluded.value, updated_at=excluded.updated_at`, key, value, time.Now().Unix())
	return err
}

func mustAtoi(s string) int {
	n, _ := strconv.Atoi(strings.TrimSpace(s))
	return n
}

// episodeRangeSize is the admin-set number of episodes per range tab on the
// drama page and in the player sheet, clamped to the validated range.
func (s *Server) episodeRangeSize() int {
	n := mustAtoi(s.st.AdminSetting(episodeRangeSizeKey))
	if n < 6 || n > 48 {
		n = 24
	}
	return n
}

// AdminSetting returns one effective value (default when unset).
func (s *Store) AdminSetting(key string) string {
	if m, err := s.AdminSettings(); err == nil {
		return m[key]
	}
	if spec, ok := adminSettingSpecFor(key); ok {
		return spec.def
	}
	return ""
}

// CountSessions counts live sessions (not revoked, not expired).
func (s *Store) CountSessions() (int, error) {
	var n int
	err := s.reader().QueryRow(`SELECT COUNT(*) FROM sessions WHERE revoked_at=0 AND expires_at>?`, time.Now().Unix()).Scan(&n)
	return n, err
}

// CountProfiles counts all profiles.
func (s *Store) CountProfiles() (int, error) {
	var n int
	err := s.reader().QueryRow(`SELECT COUNT(*) FROM profiles`).Scan(&n)
	return n, err
}

// GenreCounts returns (genres, drama-genre links).
func (s *Store) GenreCounts() (int, int, error) {
	var g, links int
	if err := s.reader().QueryRow(`SELECT COUNT(*) FROM genres`).Scan(&g); err != nil {
		return 0, 0, err
	}
	if err := s.reader().QueryRow(`SELECT COUNT(*) FROM drama_genres`).Scan(&links); err != nil {
		return 0, 0, err
	}
	return g, links, nil
}

// ReviewCountsByStatus returns pending/approved/rejected totals.
func (s *Store) ReviewCountsByStatus() (pending, approved, rejected int, err error) {
	err = s.reader().QueryRow(`SELECT
		COALESCE(SUM(CASE WHEN status='pending' THEN 1 ELSE 0 END),0),
		COALESCE(SUM(CASE WHEN status='approved' THEN 1 ELSE 0 END),0),
		COALESCE(SUM(CASE WHEN status='rejected' THEN 1 ELSE 0 END),0) FROM reviews`).Scan(&pending, &approved, &rejected)
	return pending, approved, rejected, err
}
